package app

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLTagWritebackAPISamples(t *testing.T) {
	application := newIntegrationTestApplication(t, withPausedScanTimers)
	admin := application.createUser(t, "admin")
	samples := newAPISampleRecorder(t, application)
	samples.scope = "tag-writeback"
	samples.forbid(admin.token)
	call := func(name, method, path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		response := application.request(t, method, "/api/v1/admin/tag-writeback"+path, body, &admin, map[string]string{"X-Request-ID": sampleRequestID})
		samples.record("tag-writeback/"+name, response, status)
		return response
	}
	folder := createLibraryDirectory(t, application, "华语")
	root := createRoot(t, application, admin, folder, "tag-samples")
	writeSyntheticTrack(t, filepath.Join(folder, "夜航", "01.flac"), 32, "ALBUM=夜航", "TITLE=Track 01", "ARTIST=林夕澄", "TRACKNUMBER=1")
	runScan(t, application, &admin)
	var release string
	requireCurationOK(t, application.database.QueryRow(`SELECT id FROM releases`).Scan(&release))
	path := "/releases/" + release
	start := map[string]any{"kind": "write", "scope": map[string]string{"type": "library"}, "request_key": uuid.New()}
	call("latest-empty", "GET", "/runs/latest", nil, 200)
	call("release-state", "GET", path+"/state", nil, 200)
	call("preview-denied", "GET", path, nil, 200)
	call("no-authorized-root", "POST", "/runs", start, 409)
	call("invalid-scope", "POST", "/summary", map[string]any{"scope": map[string]string{"type": "root"}}, 400)
	call("not-found", "GET", "/runs/"+uuid.New(), nil, 404)
	mustExec(t, application, `UPDATE library_roots SET tag_writeback_enabled=true WHERE id=$1`, root)
	call("preview-unchanged", "GET", path, nil, 200)
	mustExec(t, application, `UPDATE tracks SET cue_parent_relative_path=relative_path`)
	call("preview-cue", "GET", path, nil, 200)
	mustExec(t, application, `UPDATE tracks SET cue_parent_relative_path=NULL`)
	mustExec(t, application, `UPDATE catalog_field_layers SET shown=false WHERE field='title'`)
	mustExec(t, application, `INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown)
	 SELECT m.release_id,t.id,'title','manual','',1,'"灯塔"',true,true FROM media m JOIN tracks t ON t.medium_id=m.id
	 UNION ALL SELECT id,NULL,'title','manual','',1,'"夜航（现场）"'::jsonb,true,true FROM releases`)
	call("preview-changes", "GET", path, nil, 200)
	call("summary", "POST", "/summary", map[string]any{"scope": start["scope"]}, 200)
	call("summary-root", "POST", "/summary", map[string]any{"scope": map[string]string{"type": "root", "root_id": root}}, 200)
	call("summary-filter", "POST", "/summary", map[string]any{"scope": map[string]string{"type": "filter", "q": "夜航"}}, 200)
	requireCurationOK(t, os.WriteFile(filepath.Join(folder, "夜航", "01.lrc"), []byte("[00:01]合成歌词"), 0600))
	mustExec(t, application, `INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown)
	 SELECT m.release_id,t.id,'lyrics','manual','',1,'"合成歌词"',true,true FROM media m JOIN tracks t ON t.medium_id=m.id`)
	call("preview-kept", "GET", path, nil, 200)
	mustExec(t, application, `INSERT INTO scan_runs(id,status,started_at) VALUES($1,'running',now())`, uuid.New())
	started := call("start", "POST", "/runs", start, 202)
	id := decodeJSONMap(t, started)["run"].(map[string]any)["id"].(string)
	start["request_key"] = uuid.New()
	call("already-running", "POST", "/runs", start, 409)
	deadline := time.Now().Add(10 * time.Second)
	for countRows(t, application, `SELECT count(*) FROM tag_writeback_runs WHERE waiting='scan_running'`) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	call("waiting", "GET", "/runs/"+id, nil, 200)
	call("latest-running", "GET", "/runs/latest", nil, 200)
	call("cancel", "POST", "/runs/"+id+"/cancel", nil, 200)
	mustExec(t, application, `UPDATE tag_writeback_runs SET state='failed',reason='batch_failed' WHERE id=$1`, id)
	call("failed", "GET", "/runs/"+id, nil, 200)
	mustExec(t, application, `UPDATE tag_writeback_runs SET state='succeeded',reason=NULL,total_files=13,processed_files=13,changed_files=1,unchanged_files=1,
	 changed_fields='{"ALBUM":1,"TITLE":1}',skipped='{"cue_release":1,"root_not_authorized":1,"root_unwritable":1,"superseded":1,"write_pending":1,"file_missing":1,"not_written":1,"source_changed":1,"unsupported_format":1,"artwork_unavailable":1,"write_failed":1}' WHERE id=$1`, id)
	mustExec(t, application, `INSERT INTO tag_writeback_files(root_id,relative_path,track_ids,run_ids,state,original_tags,original_observation,written_tags,content_fingerprint)
	 SELECT source_root_id,relative_path,ARRAY[id],ARRAY[$1::uuid],'done','{}','{}','{}',content_fingerprint FROM tracks`, id)
	call("preview-written", "GET", path, nil, 200)
	call("release-state-written", "GET", path+"/state", nil, 200)
	call("latest-batch", "GET", "/runs/latest", nil, 200)
	call("restore", "POST", "/runs", map[string]any{"kind": "restore", "scope": map[string]string{"type": "run", "run_id": id}, "request_key": uuid.New()}, 202)
	samples.finish()
}
