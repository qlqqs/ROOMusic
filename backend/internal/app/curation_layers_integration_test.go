package app

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

func TestPostgreSQLCurationLayerSettings(t *testing.T) {
	f := newCurationFixture(t)
	const path = curationBase + "/settings"
	check := func(body map[string]any, enabled bool, layers [6]bool) {
		t.Helper()
		want := map[string]bool{
			"enabled": enabled, "correction_enabled": layers[0], "correction_paused": layers[1],
			"judgement_enabled": layers[2], "judgement_paused": layers[3],
			"description_enabled": layers[4], "description_paused": layers[5],
		}
		if body != nil {
			response := f.application.request(t, http.MethodPut, path, body, &f.admin, nil)
			requireStewardAPIStatus(t, response, http.StatusOK)
			values := decodeJSONMap(t, response)
			for key, value := range want {
				if got := values[key]; got != value {
					t.Errorf("PUT %s = %v，期望 %t", key, got, value)
				}
			}
		}
		response := f.application.request(t, http.MethodGet, path, nil, &f.admin, nil)
		requireStewardAPIStatus(t, response, http.StatusOK)
		got := decodeJSONMap(t, response)
		for key, value := range want {
			if got[key] != value {
				t.Errorf("GET %s = %v，期望 %t", key, got[key], value)
			}
		}
	}
	check(nil, false, [6]bool{})
	check(map[string]any{"enabled": true, "correction_enabled": true, "judgement_enabled": true}, true, [6]bool{true, false, true, false})
	check(map[string]any{"correction_paused": true, "judgement_paused": true}, true, [6]bool{true, true, true, true})
	check(map[string]any{"enabled": false, "judgement_enabled": false}, false, [6]bool{true, true, false, true})
	check(map[string]any{"enabled": true}, true, [6]bool{true, true, false, true})
	check(map[string]any{"judgement_enabled": true, "correction_enabled": false}, true, [6]bool{false, true, true, false})
	check(map[string]any{"correction_enabled": true}, true, [6]bool{true, false, true, false})
	check(map[string]any{"description_enabled": true}, true, [6]bool{true, false, true, false, true, false})
	check(map[string]any{"description_paused": true}, true, [6]bool{true, false, true, false, true, true})
	check(map[string]any{"description_enabled": false}, true, [6]bool{true, false, true, false, false, true})
	check(map[string]any{"description_enabled": true, "description_paused": true}, true, [6]bool{true, false, true, false, true, false})
	for _, key := range []string{"correction_enabled", "correction_paused", "judgement_enabled", "judgement_paused", "description_enabled", "description_paused"} {
		response := f.application.request(t, http.MethodPut, path, map[string]any{"enabled": false, key: "true"}, &f.admin, nil)
		requireAPIError(t, response, http.StatusBadRequest, "invalid_json")
	}
	check(nil, true, [6]bool{true, false, true, false, true, false})
}

func TestPostgreSQLCurationLayerAPISamples(t *testing.T) {
	f := newCurationFixture(t)
	mustExec(t, f.application, "UPDATE users SET username='curator' WHERE id=$1", f.admin.id)
	samples := newAPISampleRecorder(t, f.application)
	samples.scope = "curation-layer-settings"
	samples.forbid(f.admin.token)
	settings := func(name, method string, body any) {
		t.Helper()
		response := f.application.request(t, method, curationBase+"/settings", body, &f.admin, nil)
		samples.record("curation/settings-"+name, response, http.StatusOK)
	}
	settings("disabled", http.MethodGet, nil)
	settings("enabled", http.MethodPut, map[string]bool{"enabled": true})
	settings("paused", http.MethodPut, map[string]any{"paused": true, "max_request_tokens": 240000})
	settings("model", http.MethodPut, map[string]any{"model": "sample-model", "daily_token_limit": nil, "max_output_tokens": 4096})
	requireStewardAPIStatus(t, f.application.request(t, http.MethodPut, curationBase+"/settings",
		map[string]bool{"paused": false, "correction_enabled": true, "judgement_enabled": true, "description_enabled": true}, &f.admin, nil), http.StatusOK)
	settings("layers-paused", http.MethodPut, map[string]bool{"correction_paused": true, "description_paused": true})

	modelClock := newProgramClock()
	redo := newRedoStageFixture(t, 1, nil, modelClock)
	redo.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"correction_enabled": false, "judgement_enabled": false})
	redo.configure(t, &redo.admin)
	samples.forbid(redo.admin.token)
	run := redo.startAndWaitForScan(t, apicontract.RedoKeepSettled)
	redo.finishProgramPass(t, run)
	// 扫描结束时间取自数据库，在轮询进度前把程序时钟推过五分钟的速率窗口。
	redo.programClock.now.Add(int64(5 * time.Minute))
	current := waitRedoProgress(t, redo.curationFixture, run.ID, "succeeded", "done", nil)
	response := redo.application.request(t, http.MethodGet, curationBase+"/progress", nil, &redo.admin, nil)
	requireRedoLayerSkipped(t, current, "corrections", "模型修正已关闭，已跳过")
	requireRedoLayerSkipped(t, current, "judgement", "模型判断已关闭，已跳过")
	samples.record("curation/redo-run-layer-skipped", response, http.StatusOK)
	english := redo.application.request(t, http.MethodGet, curationBase+"/progress", nil, &redo.admin, map[string]string{"X-ROOMusic-Locale": "en"})
	requireStewardAPIStatus(t, english, http.StatusOK)
	var progress struct {
		Run *apicontract.RedoRun `json:"redo_run"`
	}
	requireCurationOK(t, json.Unmarshal(english.Body.Bytes(), &progress))
	if progress.Run == nil {
		t.Fatal("英文进度缺少重扫结果")
	}
	requireRedoLayerSkipped(t, progress.Run, "corrections", "Model corrections are disabled. This step was skipped.")
	requireRedoLayerSkipped(t, progress.Run, "judgement", "Model judgements are disabled. This step was skipped.")
	samples.finish()
}

func requireRedoLayerSkipped(t *testing.T, run *apicontract.RedoRun, name, reason string) {
	t.Helper()
	for _, stage := range run.Stages {
		if stage.Name == name {
			if stage.State != "skipped" || stage.Reason != reason || stage.Remaining != nil {
				t.Errorf("重扫阶段 %s = %+v，期望 skipped、原因 %q 与 null 剩余", name, stage, reason)
			}
			return
		}
	}
	t.Errorf("重扫缺少 %s 阶段：%+v", name, run)
}

func TestPostgreSQLRedoWaitsForPausedModelLayer(t *testing.T) {
	for _, tc := range []struct{ layer, other, stage, reason string }{
		{"correction", "judgement", "corrections", "模型修正已暂停"},
		{"judgement", "correction", "judgement", "模型判断已暂停"},
	} {
		t.Run(tc.layer, func(t *testing.T) {
			f := newRedoStageFixture(t, 1, nil, nil)
			f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{tc.other + "_enabled": false, tc.layer + "_paused": true})
			f.configure(t, &f.admin)
			run := f.startAndWaitForScan(t, apicontract.RedoKeepSettled)
			f.finishProgramPass(t, run)
			current := waitRedoProgress(t, f.curationFixture, run.ID, "running", tc.stage, redoReason(tc.reason))
			if stage := current.Stages[current.StageIndex]; stage.State != "running" {
				t.Errorf("重扫暂停阶段 = %+v，期望 running 等待继续", stage)
			}
			cancelRedoRun(t, f.curationFixture, run.ID)
		})
	}
}

func TestPostgreSQLManualCorrectionWithLayerOff(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	f.enableWithSettings(t, map[string]any{"correction_enabled": false, "judgement_enabled": false})
	release := schedulerCorrectionScopes(t, f, 1)[0]
	response := f.application.request(t, http.MethodPost, curationBase+"/releases/"+release+"/correction", nil, &f.admin, idempotencyHeader(uuid.New()))
	requireStewardAPIStatus(t, response, http.StatusOK)
	request := f.next(t, false)
	correctionRequestItems(t, request, 1)
}

func TestPostgreSQLCorrectionLayerResumesPendingWork(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	first := schedulerCorrectionScopes(t, f, 1)[0]
	const path = curationBase + "/settings"
	f.enableWithSettings(t, map[string]any{"judgement_enabled": false})
	request := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, request, 1)
	correctionMockReply(t, mock, request)
	schedulerWait(t, "第一张专辑的修正完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 1
	})
	const values = `SELECT string_agg(id::text||':'||value, ',' ORDER BY id) FROM curation_correction_values WHERE release_id=$1 AND withdrawn_by IS NULL`
	adopted := programString(t, f.application, values, first)
	if adopted == "" {
		t.Fatal("首张专辑应已有采用的修正")
	}
	f.update(t, http.MethodPut, path, map[string]bool{"correction_enabled": false})
	second, _ := seedCorrectionRelease(t, f.application, f.rootID, "待继续目录", "待继续专辑")
	projectCorrections(t, f.application, second)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND $1=ANY(release_ids)`, second)
	if got := programString(t, f.application, values, first); got != adopted {
		t.Fatalf("关停后已采用修正=%q，期望 %q", got, adopted)
	}
	f.update(t, http.MethodPut, path, map[string]bool{"correction_enabled": true})
	request = f.nextModel(t, "mock-model", false)
	item := correctionRequestItems(t, request, 1)[0]
	if len(item.Releases) != 1 || item.Releases[0].Scan["album"] != "待继续专辑" {
		t.Fatalf("恢复后领取发行 %+v，期望待继续专辑", item.Releases)
	}
	correctionMockReply(t, mock, request)
	schedulerWait(t, "恢复后的待修正专辑已完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 2
	})
	if got := programString(t, f.application, values, first); got != adopted {
		t.Fatalf("恢复后已采用修正=%q，期望 %q", got, adopted)
	}
}
