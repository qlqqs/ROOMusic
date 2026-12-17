package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLTagWritebackLatestRestore(t *testing.T) {
	application := newIntegrationTestApplication(t, withPausedScanTimers)
	admin := application.createUser(t, "admin")
	folder := createLibraryDirectory(t, application, "批量恢复")
	root := createRoot(t, application, admin, folder, "tag-latest")
	writeSyntheticTrack(t, filepath.Join(folder, "夜航", "01.flac"), 32, "ALBUM=夜航", "TITLE=Track 01", "ARTIST=林夕澄", "TRACKNUMBER=1")
	runScan(t, application, &admin)
	mustExec(t, application, `UPDATE library_roots SET tag_writeback_enabled=true WHERE id=$1`, root)
	mustExec(t, application, `UPDATE catalog_field_layers SET shown=false WHERE field='title' AND track_id IS NULL`)
	mustExec(t, application, `INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
	 SELECT id,'title','manual','',1,'"夜航（现场）"',true,true FROM releases`)
	written := finishTagWritebackRun(t, application, &admin, "write", map[string]string{"type": "library"})
	if written["restorable"] != true || written["restorable_files"] != float64(1) {
		t.Fatalf("写入后可恢复数错误 %+v", written)
	}
	id := written["id"].(string)
	restored := finishTagWritebackRun(t, application, &admin, "restore", map[string]string{"type": "run", "run_id": id})
	latest := requestTagWritebackRun(t, application, &admin, "GET", "/latest", nil, 200)
	last, ok := latest["last_batch"].(map[string]any)
	if !ok || latest["current"] != nil || last["id"] != restored["id"] || last["kind"] != "restore" || last["restorable_files"] != float64(0) {
		t.Fatalf("最近批次没有指向整批恢复 %+v", latest)
	}
	updated := requestTagWritebackRun(t, application, &admin, "GET", "/"+id, nil, 200)["run"].(map[string]any)
	if updated["restorable"] != false || updated["restorable_files"] != float64(0) {
		t.Fatalf("恢复后原写入运行仍可恢复 %+v", updated)
	}
}

func finishTagWritebackRun(t *testing.T, application *integrationTestApplication, admin *integrationTestUser, kind string, scope map[string]string) map[string]any {
	t.Helper()
	run := requestTagWritebackRun(t, application, admin, "POST", "", map[string]any{"kind": kind, "scope": scope, "request_key": uuid.New()}, 202)["run"].(map[string]any)
	id := run["id"].(string)
	deadline := time.Now().Add(10 * time.Second)
	for run["state"] == "running" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		run = requestTagWritebackRun(t, application, admin, "GET", "/"+id, nil, 200)["run"].(map[string]any)
	}
	if run["state"] != "succeeded" || run["changed_files"] != float64(1) {
		t.Fatalf("%s 运行错误 %+v", kind, run)
	}
	return run
}

func requestTagWritebackRun(t *testing.T, application *integrationTestApplication, admin *integrationTestUser, method, suffix string, body any, status int) map[string]any {
	t.Helper()
	response := application.request(t, method, "/api/v1/admin/tag-writeback/runs"+suffix, body, admin, nil)
	if response.Code != status {
		t.Fatalf("%s %s 返回 %d：%s", method, suffix, response.Code, response.Body)
	}
	return decodeJSONMap(t, response)
}
