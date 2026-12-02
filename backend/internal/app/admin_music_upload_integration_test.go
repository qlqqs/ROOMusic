package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/library/upload"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
)

const uploadAPI = "/api/v1/library/uploads"

func TestPostgreSQLAdminMusicUpload(t *testing.T) {
	f := newUploadIntegration(t)
	base, root := f.addRoot("album-library")
	readonly, readonlyID := f.addRoot("readonly-library")
	makeUploadRootReadOnly(t, readonly)
	createAndDisableRoot(t, f.app, f.admin, createLibraryDirectory(t, f.app, "disabled-library"), "upload-inactive")
	targets := requireUploadJSON[uploadTargets](t, f.call("GET", uploadAPI+"/targets", nil), http.StatusOK).Items
	if len(targets) != 2 || targets[0].RootID != root || targets[0].Name != "album-library" || targets[0].Path != base || !targets[0].Writable || targets[0].AvailableBytes <= 0 ||
		targets[1].RootID != readonlyID || targets[1].Path != readonly || targets[1].Name != "readonly-library" || targets[1].Writable {
		t.Fatalf("启用的上传目标或可写状态不符：%+v", targets)
	}
	requireAPIError(t, f.call("POST", uploadAPI, uploadManifest(readonlyID, "", "single.flac", 4)), http.StatusServiceUnavailable, "upload_unwritable")

	paths := []string{"Album/CD1/01.flac", "Album/CD2/02.flac", "single-a.flac", "single-b.flac"}
	audio := make([][]byte, len(paths))
	for i := range paths {
		audio[i] = uploadTestAudio(t, byte(i+1), "Uploaded Track "+strconv.Itoa(i+1))
	}
	const samePath, skippedPath = "same.flac", "skipped.flac"
	sameAudio := uploadTestAudio(t, 5, "Already Present")
	existingAudio := uploadTestAudio(t, 6, "Keep Existing")
	manifest := uploadManifest(root, "Album", paths[0], len(audio[0]))
	manifest.Folders[0].Files = append(manifest.Folders[0].Files,
		upload.FileInput{RelativePath: paths[1], Size: int64(len(audio[1]))}, upload.FileInput{RelativePath: "Album/cover.log", Size: 4})
	manifest.Folders = append(manifest.Folders, upload.FolderInput{Files: []upload.FileInput{
		{RelativePath: paths[2], Size: int64(len(audio[2]))}, {RelativePath: paths[3], Size: int64(len(audio[3]))}, {RelativePath: "notes.lrc", Size: 0},
		{RelativePath: samePath, Size: int64(len(sameAudio))}, {RelativePath: skippedPath, Size: int64(len(sameAudio))},
	}})
	member := f.app.createUser(t, "user")
	for _, method := range []string{"GET", "POST"} {
		requireAPIError(t, f.app.request(t, method, uploadAPI, manifest, &member, nil), http.StatusForbidden, "forbidden")
	}
	requireAPIError(t, f.app.request(t, "GET", uploadAPI+"/targets", nil, &member, nil), http.StatusForbidden, "forbidden")

	writeUploadTestFile(t, filepath.Join(base, "Album/cover.log"), []byte("keep"))
	writeUploadTestFile(t, filepath.Join(base, samePath), sameAudio)
	writeUploadTestFile(t, filepath.Join(base, skippedPath), existingAudio)
	writeSyntheticTrack(t, filepath.Join(base, "unrelated.flac"), 20, "TITLE=Unrelated Top")
	writeSyntheticTrack(t, filepath.Join(base, "Other/unrelated.flac"), 21, "TITLE=Unrelated Subtree")
	created := f.create(manifest)
	if created.RootID == nil || *created.RootID != root || created.RootName == nil || *created.RootName != "album-library" ||
		created.FinishedAt != nil || len(created.Folders) != 2 || created.Folders[0].Name == nil || *created.Folders[0].Name != "Album" ||
		created.Folders[1].Name != nil || created.Folders[0].TrackCount != 2 || created.Folders[1].TrackCount != 4 ||
		created.Folders[0].TotalBytes != int64(len(audio[0])+len(audio[1])+4) ||
		created.Folders[1].TotalBytes != int64(len(audio[2])+len(audio[3])+2*len(sameAudio)) {
		t.Fatalf("混合清单不符：%+v", created)
	}
	first := created.Folders[0].Files[0]
	fileURL := uploadFileURL(created.ID, first.ID)
	requireAPIError(t, sendUploadChunk(t, f.app, &member, fileURL, 0, audio[0][:10]), http.StatusForbidden, "forbidden")
	f.put(created.ID, first, 0, audio[0][:10], "pending")
	stage := filepath.Join(base, ".roomusic-staging", created.ID, created.Folders[0].ID, first.ID)
	requireUploadBytes(t, stage, audio[0][:10])
	requireUploadAbsent(t, filepath.Join(base, paths[0]))
	conflict := f.chunk(created.ID, first.ID, 0, audio[0][10:])
	requireAPIError(t, conflict, http.StatusConflict, "offset_conflict")
	if got := requireUploadJSON[httpserver.APIError](t, conflict, http.StatusConflict).Error.Details["offset"]; got != "10" {
		t.Fatalf("服务端偏移应为十进制字符串 10，得到 %q", got)
	}
	requireUploadBytes(t, stage, audio[0][:10])
	f.put(created.ID, first, 10, audio[0][10:], "staged")
	f.put(created.ID, first, int64(len(audio[0])), nil, "staged")
	requireUploadAbsent(t, filepath.Join(base, paths[0]))
	f.put(created.ID, created.Folders[0].Files[1], 0, audio[1], "staged")
	f.put(created.ID, created.Folders[0].Files[2], 0, []byte("skip"), "skipped")
	f.put(created.ID, first, int64(len(audio[0])), nil, "published")
	for i, file := range created.Folders[1].Files[:2] {
		f.put(created.ID, file, 0, audio[i+2][:10], "pending")
		f.put(created.ID, file, 10, audio[i+2][10:], "staged")
	}
	looseFiles := created.Folders[1].Files
	f.put(created.ID, looseFiles[3], 0, sameAudio, "same")
	f.put(created.ID, looseFiles[4], 0, sameAudio, "skipped")
	zero := looseFiles[2]
	f.put(created.ID, zero, 0, nil, "published")
	f.put(created.ID, zero, 0, nil, "published")
	f.put(created.ID, first, int64(len(audio[0])), nil, "published")
	for i, relative := range paths {
		requireUploadBytes(t, filepath.Join(base, relative), audio[i])
	}
	requireUploadBytes(t, filepath.Join(base, "notes.lrc"), nil)
	requireUploadBytes(t, filepath.Join(base, "Album/cover.log"), []byte("keep"))
	requireUploadBytes(t, filepath.Join(base, samePath), sameAudio)
	requireUploadBytes(t, filepath.Join(base, skippedPath), existingAudio)
	requireUploadAbsent(t, filepath.Join(base, ".roomusic-staging"))
	finished := f.finishedScan(created.ID)
	if len(finished.Folders) != 2 || finished.Folders[0].TrackCount != 2 || finished.Folders[1].TrackCount != 4 {
		t.Fatalf("完成批次的组计数应保留清单音频数：%+v", finished.Folders)
	}
	if got := countRows(t, f.app, `SELECT count(*) FROM scan_runs WHERE id=$1 AND scan_mode='incremental' AND NOT whole_library`, *finished.ScanID); got != 1 {
		t.Fatal("上传应启动范围增量扫描")
	}
	for i, relative := range paths {
		if got := countRows(t, f.app, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path=$2 AND title=$3 AND source_status='present'`, root, relative, "Uploaded Track "+strconv.Itoa(i+1)); got != 1 {
			t.Fatalf("%s 入库数为 %d，期望 1", relative, got)
		}
	}
	if got := countRows(t, f.app, `SELECT count(*) FROM tracks`); got != len(paths) {
		t.Fatalf("范围扫描后的曲目数为 %d，期望 %d", got, len(paths))
	}
	page := requireUploadJSON[upload.RecentPage](t, f.call("GET", uploadAPI+"?page=1", nil), http.StatusOK)
	if page.Pagination.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("最近上传页异常：%+v", page)
	}
	item := page.Items[0]
	if item.ID != created.ID || item.RootID == nil || *item.RootID != root || item.RootName == nil || *item.RootName != "album-library" ||
		item.Status != "finished" || item.ScanID == nil || *item.ScanID != *finished.ScanID || item.ScanStatus == nil || *item.ScanStatus != "succeeded" ||
		item.TrackCount != 4 || item.LooseCount != 5 || item.FailedCount != 0 || item.SkippedCount != 2 || !slices.Equal(item.FolderNames, []string{"Album"}) {
		t.Fatalf("最近上传与清单或扫描不符：%+v", item)
	}
}

func TestPostgreSQLAdminMusicUploadLooseScanScope(t *testing.T) {
	f := newUploadIntegration(t)
	base, root := f.addRoot("loose-library")
	paths := []string{"removed.flac", "changed.flac", "Nested/removed.flac", "Nested/changed.flac"}
	mtime := time.Now().Add(-time.Hour)
	for i, relative := range paths {
		full := filepath.Join(base, relative)
		writeSyntheticTrack(t, full, byte(i+30), "TITLE=Original "+strconv.Itoa(i), "ALBUM=Original Album")
		if err := os.Chtimes(full, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	runScan(t, f.app, &f.admin)
	originalIDs := make([]string, len(paths))
	for i, relative := range paths {
		if err := f.app.database.QueryRowContext(t.Context(), `SELECT id FROM tracks WHERE source_root_id=$1 AND relative_path=$2 AND source_status='present'`, root, relative).Scan(&originalIDs[i]); err != nil {
			t.Fatalf("读取原曲目 %s：%v", relative, err)
		}
		full := filepath.Join(base, relative)
		if i%2 == 0 {
			if err := os.Remove(full); err != nil {
				t.Fatal(err)
			}
		} else {
			writeSyntheticTrack(t, full, byte(i+30), "TITLE=Changed Metadata", "ALBUM=Original Album")
			changed := mtime.Add(time.Minute)
			if err := os.Chtimes(full, changed, changed); err != nil {
				t.Fatal(err)
			}
		}
	}
	audio := uploadTestAudio(t, 40, "Loose Track")
	batch := f.create(uploadManifest(root, "", "new.flac", len(audio)))
	f.put(batch.ID, batch.Folders[0].Files[0], 0, audio, "published")
	finished := f.finishedScan(batch.ID)
	if got := countRows(t, f.app, `SELECT count(*) FROM scan_runs WHERE id=$1 AND count_complete AND files_total=1 AND files_processed=1`, *finished.ScanID); got != 1 {
		t.Fatal("零散文件扫描的计数与处理范围应各为一个文件")
	}
	if got := countRows(t, f.app, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path='new.flac' AND title='Loose Track' AND source_status='present'`, root); got != 1 {
		t.Fatalf("新增零散曲目的入库数为 %d", got)
	}
	for i, relative := range paths {
		if got := countRows(t, f.app, `SELECT count(*) FROM tracks WHERE id=$1 AND source_root_id=$2 AND relative_path=$3 AND title=$4 AND source_status='present'`,
			originalIDs[i], root, relative, "Original "+strconv.Itoa(i)); got != 1 {
			t.Errorf("扫描影响了范围之外的曲目 %s", relative)
		}
	}
}

func TestPostgreSQLAdminMusicUploadCompetingBatches(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		seed        byte
	}{
		{"same", "same", 50},
		{"different", "skipped", 51},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newUploadIntegration(t)
			base, root := f.addRoot("race-library")
			const path = "Album/01.flac"
			firstAudio, secondAudio := uploadTestAudio(t, 50, "Winner"), uploadTestAudio(t, tc.seed, "Winner")
			first := f.create(uploadManifest(root, "Album", path, len(firstAudio)))
			input := uploadManifest(root, "Album", path, len(secondAudio))
			input.Folders[0].Files = append(input.Folders[0].Files, upload.FileInput{RelativePath: "Album/notes.lrc", Size: 4})
			second := f.create(input)
			// 附件仍待传时，后发布批次已判定音频可暂存。另一批随后占用目标路径。
			f.put(second.ID, second.Folders[0].Files[0], 0, secondAudio, "staged")
			f.put(first.ID, first.Folders[0].Files[0], 0, firstAudio, "published")
			f.finishedScan(first.ID)
			f.put(second.ID, second.Folders[0].Files[1], 0, []byte("note"), "published")
			f.put(second.ID, second.Folders[0].Files[0], int64(len(secondAudio)), nil, tc.state)
			f.finishedScan(second.ID)
			requireUploadBytes(t, filepath.Join(base, path), firstAudio)
			requireUploadAbsent(t, filepath.Join(base, ".roomusic-staging"))
		})
	}
}

func TestPostgreSQLAdminMusicUploadRootUnavailable(t *testing.T) {
	for _, action := range []string{"disable", "remove"} {
		t.Run(action, func(t *testing.T) {
			f := newUploadIntegration(t)
			base, root := f.addRoot(action + "-library")
			input := uploadManifest(root, "", "single.flac", 4)
			batch := f.create(input)
			file := batch.Folders[0].Files[0]
			f.put(batch.ID, file, 0, []byte("ab"), "pending")
			requireUploadBytes(t, filepath.Join(base, ".roomusic-staging", batch.ID, batch.Folders[0].ID, file.ID), []byte("ab"))
			if action == "disable" {
				requireUploadJSON[map[string]any](t, f.call("PATCH", "/api/v1/library-roots/"+root,
					map[string]any{"status": "disabled", "expected_revision": 1}, "upload-disable"), http.StatusOK)
			} else {
				// 根没有删除路由，用隔离库执行删除来验证外键和建批路径。
				mustExec(t, f.app, `DELETE FROM library_roots WHERE id=$1`, root)
			}
			requireAPIError(t, f.call("POST", uploadAPI, input), http.StatusConflict, "root_disabled")
			requireAPIError(t, f.chunk(batch.ID, file.ID, 2, []byte("cd")), http.StatusConflict, "root_disabled")
			got := requireUploadJSON[upload.Batch](t, f.call("DELETE", uploadAPI+"/"+batch.ID, nil), http.StatusOK)
			if got.Status != "cancelled" || got.Folders[0].Status != "cancelled" || got.Folders[0].Files[0].State != "cancelled" || got.ScanID != nil {
				t.Fatalf("无法取消不可用目录的批次：%+v", got)
			}
			if action == "remove" && (got.RootID != nil || got.RootName != nil) {
				t.Fatalf("目录移除后批次的目录字段应为空：%+v", got.BatchInfo)
			}
			requireUploadAbsent(t, filepath.Join(base, ".roomusic-staging"))
			requireUploadAbsent(t, filepath.Join(base, "single.flac"))
		})
	}
}

func TestPostgreSQLAdminMusicUploadDefersScan(t *testing.T) {
	f := newUploadIntegration(t)
	_, root := f.addRoot("queued-library")
	_, competingRoot := f.addRoot("busy-library")
	busyAudio := uploadTestAudio(t, 60, "First Scan")
	busy := f.create(uploadManifest(competingRoot, "", "busy.flac", len(busyAudio)))
	queuedAudio := uploadTestAudio(t, 61, "Queued Scan")
	queued := f.create(uploadManifest(root, "", "queued.flac", len(queuedAudio)))
	release := lockUploadScanWrites(t, f.app)
	f.put(busy.ID, busy.Folders[0].Files[0], 0, busyAudio, "published")
	active := f.get(busy.ID)
	if active.ScanID == nil || active.ScanStatus == nil || *active.ScanStatus != "running" {
		t.Fatalf("未建立占用协调锁的扫描：%+v", active.BatchInfo)
	}
	f.put(queued.ID, queued.Folders[0].Files[0], 0, queuedAudio, "published")
	if got := f.get(queued.ID); got.Status != "finished" || got.ScanID != nil || got.ScanStatus != nil {
		t.Fatalf("扫描协调锁占用期间批次应已完成且尚未关联扫描：%+v", got.BatchInfo)
	}
	release()
	if got := f.waitForDeferredScan(queued.ID); *got.ScanID == *active.ScanID {
		t.Fatal("上传批次错误地关联了占用协调锁的扫描")
	}
}

func TestPostgreSQLAdminMusicUploadDefersScanWithoutRunningScan(t *testing.T) {
	f := newUploadIntegration(t)
	base, root := f.addRoot("locked-library")
	const relative, title = "queued.flac", "Queued While Locked"
	audio := uploadTestAudio(t, 62, title)
	batch := f.create(uploadManifest(root, "", relative, len(audio)))
	file := batch.Folders[0].Files[0]
	f.put(batch.ID, file, 0, audio[:10], "pending")

	holder, err := f.app.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	// 目录改址等事务可以占用同一把锁，此时没有运行中的扫描记录。
	const scanLockClass = 0x5343414e
	if _, err := holder.ExecContext(t.Context(), `SELECT pg_advisory_xact_lock($1::int, hashtext(current_schema()))`, scanLockClass); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, f.app, `SELECT count(*) FROM scan_runs WHERE status='running'`); n != 0 {
		t.Fatalf("期望没有运行中的扫描，得到 %d 条", n)
	}
	f.put(batch.ID, file, 10, audio[10:], "published")
	requireUploadBytes(t, filepath.Join(base, relative), audio)
	if got := f.get(batch.ID); got.Status != "finished" || got.FinishedAt == nil || got.ScanID != nil || got.ScanStatus != nil {
		t.Fatalf("扫描协调锁占用期间批次应已完成且尚未关联扫描：%+v", got.BatchInfo)
	}
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	f.waitForDeferredScan(batch.ID)
	if n := countRows(t, f.app, `SELECT count(*) FROM tracks WHERE source_root_id=$1 AND relative_path=$2 AND title=$3 AND source_status='present'`, root, relative, title); n != 1 {
		t.Fatalf("后台扫描应入库一首上传曲目，得到 %d 首", n)
	}
}

type uploadTargets struct {
	Items []upload.Target `json:"items"`
}

type uploadIntegration struct {
	t     *testing.T
	app   *integrationTestApplication
	admin integrationTestUser
}

func newUploadIntegration(t *testing.T) uploadIntegration {
	t.Helper()
	app := newIntegrationTestApplication(t, withPausedScanTimers)
	return uploadIntegration{t: t, app: app, admin: app.createUser(t, "admin")}
}

func (f uploadIntegration) addRoot(name string) (string, string) {
	f.t.Helper()
	path := createLibraryDirectory(f.t, f.app, name)
	return path, createRoot(f.t, f.app, f.admin, path, "upload-root-"+name)
}

func (f uploadIntegration) call(method, url string, body any, key ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	headers := map[string]string{"X-Request-ID": sampleRequestID}
	if len(key) != 0 {
		headers["Idempotency-Key"] = key[0]
	}
	return f.app.request(f.t, method, url, body, &f.admin, headers)
}

func (f uploadIntegration) create(input upload.Manifest) upload.Batch {
	f.t.Helper()
	return requireUploadJSON[upload.Batch](f.t, f.call("POST", uploadAPI, input), http.StatusCreated)
}

func (f uploadIntegration) get(id string) upload.Batch {
	f.t.Helper()
	return requireUploadJSON[upload.Batch](f.t, f.call("GET", uploadAPI+"/"+id, nil), http.StatusOK)
}

func (f uploadIntegration) chunk(batchID, fileID string, offset int64, chunk []byte) *httptest.ResponseRecorder {
	f.t.Helper()
	return sendUploadChunk(f.t, f.app, &f.admin, uploadFileURL(batchID, fileID), offset, chunk)
}

func (f uploadIntegration) put(batchID string, file upload.File, offset int64, chunk []byte, want string) *httptest.ResponseRecorder {
	f.t.Helper()
	response := f.chunk(batchID, file.ID, offset, chunk)
	got := requireUploadJSON[upload.File](f.t, response, http.StatusOK)
	if got.ID != file.ID || got.RelativePath != file.RelativePath || got.Size != file.Size ||
		got.State != want || got.Received != offset+int64(len(chunk)) || got.Error != nil {
		f.t.Fatalf("文件 %s 应为 %s，偏移 %d，得到 %+v", file.RelativePath, want, offset+int64(len(chunk)), got)
	}
	return response
}

func (f uploadIntegration) finishedScan(id string) upload.Batch {
	f.t.Helper()
	batch := f.get(id)
	if batch.Status != "finished" || batch.ScanID == nil || batch.FinishedAt == nil || batch.FinishedAt.Before(batch.CreatedAt) || batch.UpdatedAt.Before(batch.CreatedAt) {
		f.t.Fatalf("上传批次未完成或未关联扫描：%+v", batch.BatchInfo)
	}
	if got := waitForScanToFinish(f.t, f.app, *batch.ScanID); got != "succeeded" {
		f.t.Fatalf("上传扫描状态为 %q，期望 succeeded", got)
	}
	return batch
}

func (f uploadIntegration) waitForDeferredScan(id string) upload.Batch {
	f.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for f.get(id).ScanID == nil {
		if time.Now().After(deadline) {
			f.t.Fatal("释放协调锁后后台未补写扫描 ID")
		}
		time.Sleep(25 * time.Millisecond)
	}
	return f.finishedScan(id)
}

func lockUploadScanWrites(t *testing.T, app *integrationTestApplication) func() {
	t.Helper()
	tx, err := app.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	if _, err := tx.ExecContext(t.Context(), "LOCK TABLE tracks IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}
}

func makeUploadRootReadOnly(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(dir, 0755); err != nil {
			t.Error(err)
		}
	})
}

func uploadTestAudio(t *testing.T, seed byte, title string) []byte {
	t.Helper()
	return parsertest.FLACWithAudio(t, [16]byte{seed}, bytes.Repeat([]byte{seed}, 64),
		"TITLE="+title, "ARTIST=Upload Artist", "ALBUM=Upload Album", "TRACKNUMBER=1")
}

func uploadManifest(root, folder, relative string, size int) upload.Manifest {
	group := upload.FolderInput{Files: []upload.FileInput{{RelativePath: relative, Size: int64(size)}}}
	if folder != "" {
		group.Name = &folder
	}
	return upload.Manifest{RootID: root, Folders: []upload.FolderInput{group}}
}

func uploadFileURL(batchID, fileID string) string {
	return uploadAPI + "/" + batchID + "/files/" + fileID
}

func sendUploadChunk(t *testing.T, app *integrationTestApplication, user *integrationTestUser, url string, offset int64, chunk []byte) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(http.MethodPut, url+"?offset="+strconv.FormatInt(offset, 10), bytes.NewReader(chunk))
	request.Host = "roomusic.test"
	request.Header.Set("Content-Type", "application/octet-stream")
	request.Header.Set("Origin", app.origin)
	request.Header.Set("X-Request-ID", sampleRequestID)
	request.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: user.token})
	response := httptest.NewRecorder()
	app.handler.ServeHTTP(response, request)
	return response
}

func requireUploadJSON[T any](t *testing.T, response *httptest.ResponseRecorder, status int) T {
	t.Helper()
	var result T
	if response.Code != status || response.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("期望 HTTP %d JSON，实际为 %d %q：%s", status, response.Code, response.Header().Get("Content-Type"), response.Body)
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("解码上传响应：%v", err)
	}
	return result
}

func requireUploadAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("路径应不存在 %q：%v", path, err)
	}
}

func requireUploadBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	if actual, err := os.ReadFile(path); err != nil || !bytes.Equal(actual, want) {
		t.Fatalf("文件 %q 内容不符，得到 %d 字节，期望 %d 字节，错误 %v", path, len(actual), len(want), err)
	}
}

func writeUploadTestFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0644); err != nil {
		t.Fatalf("写入合成上传文件：%v", err)
	}
}
