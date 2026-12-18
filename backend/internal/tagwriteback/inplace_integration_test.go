package tagwriteback

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func firstWritebackFile(t *testing.T) (*writebackFixture, batchRequest, string) {
	t.Helper()
	fixture := newWritebackFixture(t)
	batch := fixture.album(t)
	batch.Limit = 1
	checkWriteback(t, fixture.lib.SaveTagWriteback(t.Context(), fixture.root, true))
	return fixture, batch, filepath.Join(fixture.dir, "01.flac")
}

func assertNoWritebackCopies(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	checkWriteback(t, err)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".roomusic-tagwrite-") || strings.HasPrefix(entry.Name(), ".roomusic-tagcopy-") {
			t.Errorf("残留标签副本或写回标记 %s", entry.Name())
		}
	}
}

func assertWritebackDone(t *testing.T, fixture *writebackFixture, name string) {
	t.Helper()
	assertNoWritebackCopies(t, fixture.dir)
	info, err := os.Stat(name)
	checkWriteback(t, err)
	var state string
	var size, physicalSize, physicalNS int64
	var modified time.Time
	checkWriteback(t, fixture.db.QueryRowContext(t.Context(), `SELECT w.state,t.source_size,t.source_modified_at,b.physical_size,b.physical_ns
	 FROM tag_writeback_files w JOIN tracks t ON t.id=w.track_ids[1]
	 JOIN tag_writeback_baselines b ON b.root_id=w.root_id AND b.relative_path=w.relative_path
	 WHERE w.relative_path=$1 AND w.pending IS NULL`, filepath.Base(name)).Scan(&state, &size, &modified, &physicalSize, &physicalNS))
	if state != "done" || size != info.Size() || !modified.Equal(info.ModTime().Truncate(time.Microsecond)) ||
		physicalSize != info.Size() || physicalNS != info.ModTime().UnixNano() {
		t.Fatalf("登记 %s，曲目 (%d, %v)，物理基线 (%d, %d)，原件 (%d, %v)", state, size, modified, physicalSize, physicalNS, info.Size(), info.ModTime())
	}
}

func TestPostgreSQLTagWritebackInPlaceIdentity(t *testing.T) {
	fixture, batch, name := firstWritebackFile(t)
	checkWriteback(t, os.Chmod(name, 0640))
	before, err := os.Stat(name)
	checkWriteback(t, err)
	result, err := fixture.service.writeBatch(t.Context(), batch)
	checkWriteback(t, err)
	if result.Summary.ChangedFiles != 1 || !slices.Equal(readTags(t, name)["ALBUM"], []string{"Corrected"}) {
		t.Fatalf("未写入修正专辑名 %+v", result)
	}
	after, err := os.Stat(name)
	checkWriteback(t, err)
	old, current := before.Sys().(*syscall.Stat_t), after.Sys().(*syscall.Stat_t)
	if !os.SameFile(before, after) || before.Mode() != after.Mode() || old.Uid != current.Uid || old.Gid != current.Gid {
		t.Fatalf("写回改变了文件身份或权限，写前 %+v，写后 %+v", old, current)
	}
	assertWritebackDone(t, fixture, name)
}

func TestPostgreSQLTagWritebackInPlaceHardLink(t *testing.T) {
	fixture, batch, name := firstWritebackFile(t)
	ctx := t.Context()
	link := name + ".link"
	checkWriteback(t, os.Link(name, link))
	unchanged := unchangedFiles(t, name, link)
	preview, err := fixture.service.PreviewRelease(ctx, batch.ReleaseIDs[0])
	checkWriteback(t, err)
	if preview.Files[0].RelativePath != filepath.Base(name) || preview.Files[0].Reason != "hard_linked" || preview.Summary.Skipped["hard_linked"] != 1 {
		t.Errorf("预览未标明硬链接 %+v", preview)
	}
	t.Run("范围汇总", func(t *testing.T) {
		summary, err := fixture.service.Summary(t.Context(), Scope{Type: "releases", ReleaseIDs: batch.ReleaseIDs})
		checkWriteback(t, err)
		if summary.ChangedFiles != 2 || summary.Skipped["hard_linked"] != 0 {
			t.Errorf("范围汇总应按数据库预估两首曲目均有改动 %+v", summary)
		}
	})
	result, err := fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	if result.Summary.Skipped["hard_linked"] != 1 || result.Summary.ChangedFiles != 0 || fixture.scalar(t, `SELECT count(*) FROM tag_writeback_files`) != "0" {
		t.Fatalf("写入未跳过硬链接 %+v", result)
	}
	unchanged()

	// 先完成一次写入，确保还原时有可用的原值登记。
	checkWriteback(t, os.Remove(link))
	result, err = fixture.service.writeBatch(ctx, batch)
	checkWriteback(t, err)
	if result.Summary.ChangedFiles != 1 {
		t.Fatalf("移除硬链接后未写入 %+v", result)
	}
	checkWriteback(t, os.Link(name, link))
	unchanged = unchangedFiles(t, name, link)
	result, err = fixture.service.restoreBatch(ctx, batch)
	checkWriteback(t, err)
	if result.Summary.Skipped["hard_linked"] != 1 || result.Summary.ChangedFiles != 0 {
		t.Fatalf("还原未跳过硬链接 %+v", result)
	}
	unchanged()
	assertWritebackDone(t, fixture, name)
}

func TestPostgreSQLTagWritebackInPlaceRecovery(t *testing.T) {
	for _, scene := range []string{"仅副本", "半写", "半写后新增硬链接", "写完后未提交"} {
		t.Run(scene, func(t *testing.T) {
			fixture, batch, name := firstWritebackFile(t)
			ctx := t.Context()
			unchanged := unchangedFiles(t, name)
			_, files := prepareWritebackCopies(t, fixture.service, batch, &batchResult{})
			if len(files) != 1 || fixture.scalar(t, `SELECT state FROM tag_writeback_files WHERE pending IS NOT NULL`) != "writing" {
				t.Fatal("未登记待写回副本")
			}
			job := files[0].pending
			temp := filepath.Join(fixture.dir, job.Temp)
			want := readAudio(t, temp)
			link := name + ".link"
			switch scene {
			case "仅副本":
				checkWriteback(t, fixture.service.Cleanup(ctx))
				unchanged()
				assertNoWritebackCopies(t, fixture.dir)
				if fixture.scalar(t, `SELECT state FROM tag_writeback_files WHERE pending IS NULL`) != "failed" {
					t.Fatal("未放弃首次写入")
				}
				return
			case "写完后未提交":
				checkWriteback(t, os.WriteFile(name, want, 0))
				// 明确区分原件与副本时间，防止误用登记里的副本时间改基。
				modified := time.Unix(0, job.NewNS).Add(-time.Hour)
				checkWriteback(t, os.Chtimes(name, modified, modified))
				checkWriteback(t, os.Remove(temp))
				unchanged = unchangedFiles(t, name)
			default:
				marker, err := job.markerName()
				checkWriteback(t, err)
				checkWriteback(t, os.Rename(temp, filepath.Join(fixture.dir, marker)))
				before := readAudio(t, name)
				// 只覆盖至首个不同字节，保留其余旧标签。
				n := 0
				for n < min(len(before), len(want)) && before[n] == want[n] {
					n++
				}
				if n == min(len(before), len(want)) {
					t.Fatal("未找到可部分覆盖的标签")
				}
				file, err := os.OpenFile(name, os.O_WRONLY, 0)
				checkWriteback(t, err)
				_, err = file.Write(want[:n+1])
				checkWriteback(t, errors.Join(err, file.Close()))
				if mixed := readAudio(t, name); bytes.Equal(mixed, before) || bytes.Equal(mixed, want) {
					t.Fatal("未构造出半写现场")
				}
				if scene == "半写后新增硬链接" {
					checkWriteback(t, os.Link(name, link))
				}
			}
			checkWriteback(t, fixture.service.Cleanup(ctx))
			if !bytes.Equal(readAudio(t, name), want) {
				t.Fatal("对账后原件与完整副本不同")
			}
			if scene == "半写后新增硬链接" && !bytes.Equal(readAudio(t, link), want) {
				t.Fatal("未补完硬链接指向的半写原件")
			}
			if scene == "写完后未提交" {
				unchanged()
			}
			assertWritebackDone(t, fixture, name)
		})
	}
}

func TestPostgreSQLTagWritebackInPlaceRetry(t *testing.T) {
	fixture, batch, name := firstWritebackFile(t)
	ctx := t.Context()
	checkWriteback(t, os.Chmod(name, 0400))
	probe, err := os.OpenFile(name, os.O_RDWR, 0)
	if err == nil {
		checkWriteback(t, probe.Close())
		t.Skip("当前进程仍可写只读文件，无法模拟写回权限错误")
	}
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatal(err)
	}
	unchanged := unchangedFiles(t, name)
	if _, err = fixture.service.writeBatch(ctx, batch); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("写回只读文件未返回权限错误 %v", err)
	}
	unchanged()
	temp := fixture.scalar(t, `SELECT pending->>'Temp' FROM tag_writeback_files WHERE state='writing' AND relative_path=$1`, filepath.Base(name))
	marker, err := (pending{Temp: temp}).markerName()
	checkWriteback(t, err)
	want := readAudio(t, filepath.Join(fixture.dir, marker))
	if _, err := os.Stat(filepath.Join(fixture.dir, temp)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("写回失败后副本未改名 %v", err)
	}
	checkWriteback(t, os.Chmod(name, 0600))
	checkWriteback(t, fixture.service.Cleanup(ctx))
	if !bytes.Equal(readAudio(t, name), want) || !slices.Equal(readTags(t, name)["ALBUM"], []string{"Corrected"}) {
		t.Fatal("恢复写权限后未按标记补完写回")
	}
	assertWritebackDone(t, fixture, name)
}
