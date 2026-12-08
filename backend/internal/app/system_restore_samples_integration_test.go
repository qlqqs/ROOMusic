package app

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
)

func recordSystemRestoreSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	latest, err := postgres.LatestMigrationVersion()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	app, service := newSystemRestoreApplication(t, syntheticSystemRestoreSettings(dir), systemRestoreRunner{latest: latest}, func() {})
	admin, member := app.createUser(t, "admin"), app.createUser(t, "user")
	samples.forbid(admin.token)
	samples.forbid(member.token)
	call := func(method, path string, body any) *httptest.ResponseRecorder {
		return app.request(t, method, path, body, &admin, map[string]string{"X-Request-ID": sampleRequestID})
	}
	recordError := func(code string, response *httptest.ResponseRecorder, status int) {
		t.Helper()
		requireAPIError(t, response, status, code)
		samples.record("errors/backup-restore-"+strings.ReplaceAll(code, "_", "-"), response, status)
	}

	startPath := backupSystemPath + "/uploads"
	start := func(size int64) *httptest.ResponseRecorder {
		return call(http.MethodPost, startPath, map[string]int64{"size_bytes": size})
	}
	recordError("invalid_input", start(0), 400)
	badJSON := systemBackupUploadRequest(app, http.MethodPost, startPath, strings.NewReader("{"), &admin, map[string]string{"Content-Type": "application/json"})
	response := httptest.NewRecorder()
	app.handler.ServeHTTP(response, badJSON)
	recordError("invalid_json", response, 400)
	recordError("insufficient_storage", start(math.MaxInt64), 507)
	recordError("backup_upload_not_found", call(http.MethodPost, startPath+"/unknown/complete", nil), 404)

	const badArchive = "文本"
	badSession := systemDecodeStatus[backup.Upload](t, start(int64(len(badArchive))), http.StatusCreated)
	badPath := startPath + "/" + badSession.ID
	t.Cleanup(func() { _ = service.CancelUpload(badSession.ID) })
	if chunk := systemBackupChunk(app, badPath, 0, strings.NewReader(badArchive), &admin); chunk.Code != http.StatusNoContent {
		t.Fatalf("录样本时写入无效归档分块：%d %s", chunk.Code, chunk.Body)
	}
	recordError("invalid_backup", call(http.MethodPost, badPath+"/complete", nil), 422)
	systemRequireEmptyBackupDirectory(t, dir)

	const archive = "PGDMP-roomusic"
	started := start(int64(len(archive)))
	samples.record("system/backup-upload-started", started, 201)
	session := systemDecodeStatus[backup.Upload](t, started, http.StatusCreated)
	t.Cleanup(func() { _ = service.CancelUpload(session.ID) })
	path := startPath + "/" + session.ID
	recordError("backup_upload_busy", start(1), 409)
	recordError("offset_mismatch", systemBackupChunk(app, path, 1, strings.NewReader("x"), &admin), 409)
	recordError("chunk_too_large", systemBackupChunk(app, path, 0, strings.NewReader(strings.Repeat("x", backup.MaxChunkSize+1)), &admin), 413)
	recordError("upload_incomplete", call(http.MethodPost, path+"/complete", nil), 409)
	if chunk := systemBackupChunk(app, path, 0, strings.NewReader(archive), &admin); chunk.Code != http.StatusNoContent {
		t.Fatalf("录样本时写入归档分块：%d %s", chunk.Code, chunk.Body)
	}
	completed := call(http.MethodPost, path+"/complete", nil)
	samples.record("system/backup-upload-completed", completed, 200)
	uploaded := systemDecode[backup.File](t, completed)
	target := backupSystemPath + "/" + uploaded.Name + "/restore"
	previewResponse := call(http.MethodGet, target, nil)
	samples.record("system/backup-restore-preview", previewResponse, 200)
	preview := systemDecode[backup.WebRestorePreview](t, previewResponse)
	if preview.BlockedReason != nil || !preview.CreatedAt.Equal(systemArchiveTime) || preview.CreatedAt.Equal(uploaded.CreatedAt) {
		t.Fatalf("预览归档时间与上传时间不符：%+v，上传时间 %v", preview, uploaded.CreatedAt)
	}

	const newerName = "roomusic-20261105-110000-manual.dump"
	systemWriteFile(t, dir, newerName, []byte("PGDMP-newer-roomusic"), systemTestNow.Add(-time.Hour))
	newerTarget := backupSystemPath + "/" + newerName + "/restore"
	newerResponse := call(http.MethodGet, newerTarget, nil)
	samples.record("system/backup-restore-preview-newer-version", newerResponse, 200)
	newer := systemDecode[backup.WebRestorePreview](t, newerResponse)
	if newer.BlockedReason == nil || *newer.BlockedReason != "newer_version" || newer.BackupMigration.Version != latest+1 {
		t.Fatalf("预览未拒绝新版本归档：%+v", newer)
	}
	recordError("newer_version", call(http.MethodPost, newerTarget, nil), 409)
	recordError("backup_not_found", call(http.MethodGet, backupSystemPath+"/unknown.dump/restore", nil), 404)
	recordError("unauthorized", app.request(t, http.MethodGet, target, nil, nil, map[string]string{"X-Request-ID": sampleRequestID}), 401)
	recordError("forbidden", app.request(t, http.MethodPost, target, nil, &member, map[string]string{"X-Request-ID": sampleRequestID}), 403)
	recordError("origin_required", app.request(t, http.MethodPost, target, nil, &admin, map[string]string{"X-Request-ID": sampleRequestID, "Origin": ""}), 403)
	recordError("origin_forbidden", app.request(t, http.MethodPost, target, nil, &admin, map[string]string{"X-Request-ID": sampleRequestID, "Origin": "https://external.test"}), 403)

	app.database.SetMaxOpenConns(1)
	if _, err := app.database.ExecContext(t.Context(), "SET ROLE pg_read_all_data"); err != nil {
		t.Fatal(err)
	}
	permissionResponse := call(http.MethodGet, target, nil)
	samples.record("system/backup-restore-preview-permission", permissionResponse, 200)
	permission := systemDecode[backup.WebRestorePreview](t, permissionResponse)
	if permission.BlockedReason == nil || *permission.BlockedReason != "permission" {
		t.Fatalf("预览未报告建库权限：%+v", permission)
	}
	recordError("permission", call(http.MethodPost, target, nil), 409)
	if _, err := app.database.ExecContext(t.Context(), "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	app.database.SetMaxOpenConns(0)

	lockCtx, cancelLock := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancelLock()
	holder, err := app.database.Conn(lockCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if _, err := holder.ExecContext(lockCtx, "SELECT pg_advisory_lock($1)", systemBackupLock); err != nil {
		t.Fatal(err)
	}
	recordError("backup_busy", call(http.MethodPost, target, nil), 409)
	if _, err := holder.ExecContext(lockCtx, "SELECT pg_advisory_unlock($1)", systemBackupLock); err != nil {
		t.Fatal(err)
	}
	holder.Close()

	unavailable, _ := newSystemRestoreApplication(t, syntheticSystemRestoreSettings(filepath.Join(t.TempDir(), "missing")), systemRestoreRunner{}, nil)
	otherAdmin := unavailable.createUser(t, "admin")
	headers := map[string]string{"X-Request-ID": sampleRequestID}
	recordError("restart_unavailable", unavailable.request(t, http.MethodPost, target, nil, &otherAdmin, headers), 503)
	recordError("backup_directory_not_writable", unavailable.request(t, http.MethodPost, startPath, map[string]int{"size_bytes": 1}, &otherAdmin, headers), 503)

	samples.record("system/backup-restore-requested", call(http.MethodPost, target, nil), 202)
	recordError("restore_pending", call(http.MethodPost, target, nil), 409)
	recordSystemRestoreOverviewSamples(t, samples, dir, call, uploaded, preview)
}

func recordSystemRestoreOverviewSamples(t *testing.T, samples *apiSampleRecorder, dir string, call func(string, string, any) *httptest.ResponseRecorder, uploaded backup.File, preview backup.WebRestorePreview) {
	t.Helper()
	const stateFile = ".roomusic-restore-state.json"
	safety := "roomusic-20261106-120100-pre-restore.dump"
	systemWriteFile(t, dir, safety, []byte("PGDMP-roomusic"), systemTestNow.Add(time.Minute))
	statePath := filepath.Join(dir, stateFile)
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		backup.LastRestore
		Version int    `json:"version"`
		Phase   string `json:"phase"`
		ActorID string `json:"actor_id"`
	}
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if state.Phase != "requested" || state.Name != uploaded.Name || !state.BackupCreatedAt.Equal(preview.CreatedAt) || state.BackupCreatedAt.Equal(uploaded.CreatedAt) {
		t.Fatalf("上传恢复状态应记归档创建时间：%+v，列表时间 %v", state, uploaded.CreatedAt)
	}

	finished := systemTestNow.Add(2 * time.Minute)
	state.Phase, state.FinishedAt = "finished", &finished
	for _, result := range []struct {
		name, reason string
		safety       *string
	}{
		{name: "restored", safety: &safety},
		{name: "rolled_back", reason: "restore", safety: &safety},
		{name: "failed", reason: "safety_backup"},
	} {
		state.Result, state.SafetyBackup, state.Reason = result.name, result.safety, nil
		if result.reason != "" {
			state.Reason = &result.reason
		}
		data, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(statePath, data, 0600); err != nil {
			t.Fatal(err)
		}
		response := call(http.MethodGet, backupSystemPath, nil)
		samples.record("system/backups-"+strings.ReplaceAll(result.name, "_", "-"), response, 200)
		got := systemDecode[backup.Overview](t, response)
		if got.LastRestore == nil || got.LastRestore.Result != result.name || !got.LastRestore.BackupCreatedAt.Equal(preview.CreatedAt) || (got.LastRestore.SafetyBackup == nil) != (result.safety == nil) {
			t.Fatalf("概览恢复结果不符：%+v", got.LastRestore)
		}
	}
}
