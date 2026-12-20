package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/library/upload"
)

// largeChunk 在后台发送一个最大尺寸的分块，等它进入锁外写盘（暂存文件已建立、请求尚未返回）。
// 写得太快、没赶上观察窗口时返回 false，由调用方换一个批次重试。
func (f uploadIntegration) largeChunk(stage, batch, file string, chunk []byte) (<-chan *httptest.ResponseRecorder, bool) {
	f.t.Helper()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- sendUploadChunk(f.t, f.app, &f.admin, uploadFileURL(batch, file), 0, chunk) }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Lstat(stage); err == nil {
			select {
			case response := <-done:
				done <- response
				return done, false
			default:
				return done, true
			}
		}
		select {
		case response := <-done:
			done <- response
			return done, false
		case <-time.After(100 * time.Microsecond):
		}
	}
	f.t.Fatal("10 秒内没有建立暂存文件")
	return nil, false
}

// L10：批次行锁只用于预留和提交。同一文件的分块串行；不同文件的分块在写盘期间互不阻塞；
// 写盘期间取消批次或文件夹后，锁外重建的暂存被清掉，请求返回 upload_state_conflict。
func TestPostgreSQLAdminMusicUploadChunkLocking(t *testing.T) {
	f := newUploadIntegration(t)
	base, root := f.addRoot("chunk-locking")
	big := bytes.Repeat([]byte{7}, upload.MaxChunkSize)
	stagePath := func(batch upload.Batch, folder, file int) string {
		return filepath.Join(base, ".roomusic-staging", batch.ID, batch.Folders[folder].ID, batch.Folders[folder].Files[file].ID)
	}
	// 两个文件夹：第一个里是要分两块上传的大文件，第二个里是小文件。
	create := func(name string) upload.Batch {
		t.Helper()
		manifest := uploadManifest(root, name+"-a", name+"-a/01.flac", 2*upload.MaxChunkSize)
		other := name + "-b"
		manifest.Folders = append(manifest.Folders, upload.FolderInput{Name: &other, Files: []upload.FileInput{{RelativePath: other + "/01.flac", Size: 1 << 20}}})
		return f.create(manifest)
	}
	// 观察窗口靠磁盘写入 32 MiB 并 fsync 的耗时；多试几个批次，至少要有一次在写盘期间完成观察。
	batches := 0
	retry := func(t *testing.T, attempt func(name string) bool) {
		t.Helper()
		for range 10 {
			batches++
			if attempt(fmt.Sprintf("attempt-%02d", batches)) {
				return
			}
		}
		t.Fatal("10 次都没能在写盘期间完成观察")
	}

	t.Run("same_file_same_offset", func(t *testing.T) {
		batch := create("same")
		file := batch.Folders[1].Files[0]
		chunks := [][]byte{bytes.Repeat([]byte{1}, 1<<19), bytes.Repeat([]byte{2}, 1<<19)}
		responses := make(chan struct {
			index    int
			response *httptest.ResponseRecorder
		}, 2)
		for i, chunk := range chunks {
			go func() {
				responses <- struct {
					index    int
					response *httptest.ResponseRecorder
				}{i, f.chunk(batch.ID, file.ID, 0, chunk)}
			}()
		}
		winner := -1
		for range chunks {
			r := <-responses
			switch r.response.Code {
			case http.StatusOK:
				if winner != -1 {
					t.Fatal("同一偏移的两个分块都成功")
				}
				winner = r.index
			default:
				requireAPIError(t, r.response, http.StatusConflict, "offset_conflict")
			}
		}
		if winner == -1 {
			t.Fatal("同一偏移的两个分块都失败")
		}
		requireUploadBytes(t, stagePath(batch, 1, 0), chunks[winner])
		got := f.get(batch.ID).Folders[1].Files[0]
		if got.Received != 1<<19 || got.State != "pending" {
			t.Fatalf("文件进度 %+v，期望已接收 %d 字节且等待后续分块", got, 1<<19)
		}
		// 后续分块从赢家提交的偏移续写。
		tail := []byte("tail")
		f.put(batch.ID, file, 1<<19, tail, "pending")
		requireUploadBytes(t, stagePath(batch, 1, 0), append(chunks[winner], tail...))
	})

	t.Run("different_files_concurrent", func(t *testing.T) {
		retry(t, func(name string) bool {
			batch := create(name)
			done, writing := f.largeChunk(stagePath(batch, 0, 0), batch.ID, batch.Folders[0].Files[0].ID, big)
			if writing {
				// 大文件写盘期间，另一文件的分块不等它的批次行锁。
				f.put(batch.ID, batch.Folders[1].Files[0], 0, big[:1<<10], "pending")
				select {
				case <-done:
					writing = false
				default:
				}
			}
			response := <-done
			if response.Code != http.StatusOK {
				t.Fatalf("大文件分块 HTTP %d %s", response.Code, response.Body)
			}
			return writing
		})
	})

	for _, scope := range []string{"batch", "folder"} {
		t.Run("cancel_during_write/"+scope, func(t *testing.T) {
			retry(t, func(name string) bool {
				batch := create(name)
				stage := stagePath(batch, 0, 0)
				done, writing := f.largeChunk(stage, batch.ID, batch.Folders[0].Files[0].ID, big)
				url := uploadAPI + "/" + batch.ID
				if scope == "folder" {
					url += "/folders/" + batch.Folders[0].ID
				}
				if cancel := f.call(http.MethodDelete, url, nil); cancel.Code != http.StatusOK {
					t.Fatalf("取消 %s HTTP %d %s", scope, cancel.Code, cancel.Body)
				}
				response := <-done
				conflict := response.Code == http.StatusConflict
				if conflict {
					requireAPIError(t, response, http.StatusConflict, "upload_state_conflict")
				} else if response.Code != http.StatusOK {
					t.Fatalf("取消期间的分块 HTTP %d %s", response.Code, response.Body)
				}
				// 无论分块先提交还是取消先提交，结束后都不留暂存。
				if _, err := os.Lstat(filepath.Dir(stage)); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("取消后暂存目录仍在：%v", err)
				}
				state := f.get(batch.ID)
				if file := state.Folders[0].Files[0]; file.State != "cancelled" {
					t.Fatalf("取消后文件状态 %+v", file)
				}
				if want := map[string]string{"batch": "cancelled", "folder": "uploading"}[scope]; state.Status != want {
					t.Fatalf("取消 %s 后批次状态 %s，期望 %s", scope, state.Status, want)
				}
				return writing && conflict
			})
		})
	}
}
