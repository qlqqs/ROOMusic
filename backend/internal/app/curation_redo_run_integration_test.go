package app

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const redoRunAPI = curationBase + "/redo-runs"

func redoTestBackup(t *testing.T) Option {
	return WithBackups(backup.NewService(config.Backup{Directory: t.TempDir(), DatabaseURL: "postgres://localhost/synthetic"}, nil,
		backup.WithRunner(c9BackupRunner{}), backup.WithDatabaseAccess(c9BackupDatabase{})))
}

func TestPostgreSQLRedoRun(t *testing.T) {
	t.Run("启动重放与互斥", testRedoRunStart)
	t.Run("扫描终态", testRedoRunScanEnds)
	t.Run("已定的不动", func(t *testing.T) { testRedoRunStages(t, apicontract.RedoKeepSettled) })
	t.Run("已定的也重来", func(t *testing.T) { testRedoRunStages(t, apicontract.RedoSettled) })
	t.Run("没配模型", func(t *testing.T) { testRedoRunSkipModel(t, false) })
	t.Run("模型层暂停", func(t *testing.T) { testRedoRunSkipModel(t, true) })
	t.Run("MusicBrainz停用", testRedoRunSkipQuery)
	t.Run("MusicBrainz停用时不等名字核对", func(t *testing.T) { testRedoRunNamesWithoutSource(t, apicontract.RedoKeepSettled) })
	t.Run("MusicBrainz停用且已定的也重来时不等名字核对", func(t *testing.T) { testRedoRunNamesWithoutSource(t, apicontract.RedoSettled) })
	t.Run("日限和临时故障后恢复", testRedoRunModelWait)
	t.Run("取消修正", testRedoRunCancelCorrections)
	t.Run("取消查询", testRedoRunCancelQuery)
	t.Run("取消判断", testRedoRunCancelJudgement)
	t.Run("重启继续推进", testRedoRunRestart)
	t.Run("剩余数只算能处理的专辑", testRedoRunStalledReleases)
	t.Run("读不了的文件_已定的不动", func(t *testing.T) { testRedoRunWithUnreadableFiles(t, apicontract.RedoKeepSettled) })
	t.Run("读不了的文件_已定的也重来", func(t *testing.T) { testRedoRunWithUnreadableFiles(t, apicontract.RedoSettled) })
}

func redoPost(t *testing.T, f *curationFixture, path, key string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return f.application.request(t, http.MethodPost, path, body, &f.admin, idempotencyHeader(key))
}

func redoRunResult(t *testing.T, response *httptest.ResponseRecorder, status int) *apicontract.RedoRun {
	t.Helper()
	if response.Code != status {
		t.Fatalf("重扫返回 HTTP %d，期望 %d：%s", response.Code, status, response.Body)
	}
	var result apicontract.RedoRunResult
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &result))
	if result.Run == nil || !uuid.Valid(result.Run.ID) || result.Run.StartedAt.IsZero() {
		t.Fatalf("重扫响应缺少有效运行：%s", response.Body)
	}
	return result.Run
}

func startRedoRun(t *testing.T, f *curationFixture, mode, key string) *apicontract.RedoRun {
	t.Helper()
	run := redoRunResult(t, redoPost(t, f, redoRunAPI, key, map[string]string{"mode": mode}), http.StatusAccepted)
	first := "scan"
	if mode == apicontract.RedoSettled {
		first = "backup"
	}
	if run.Mode != mode || run.State != "running" || run.Stage != first || run.StageIndex != 0 ||
		run.FinishedAt != nil || run.Reason != nil || run.Skipped == nil || len(run.Skipped) != 0 {
		t.Fatalf("重扫启动响应 %+v", run)
	}
	if first == "backup" {
		requireRedoStages(t, run, "running", "pending", "pending", "pending", "pending", "pending")
		if run.BackupName != nil || run.Reset == nil || run.Reset.Failed == nil {
			t.Fatalf("全新重做的初始备份与撤销信息错误：%+v", run)
		}
		return run
	}
	requireRedoStages(t, run, "running", "pending", "pending", "pending")
	scan := redoScanID(t, f, run)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM scan_runs WHERE id=$1 AND scan_mode='full' AND whole_library`, scan)
	return run
}

func cancelRedoRun(t *testing.T, f *curationFixture, id string) *apicontract.RedoRun {
	t.Helper()
	run := redoRunResult(t, redoPost(t, f, redoRunAPI+"/"+id+"/cancel", uuid.New(), nil), http.StatusOK)
	if run.ID != id || run.State != "canceled" || run.FinishedAt == nil || run.Reason != nil {
		t.Fatalf("取消响应 %+v", run)
	}
	return run
}

func redoScanID(t *testing.T, f *curationFixture, run *apicontract.RedoRun) string {
	t.Helper()
	return programString(t, f.application, `SELECT scan_id FROM curation_redo_runs WHERE id=$1`, run.ID)
}

func redoPreview(t *testing.T, f *curationFixture) apicontract.RedoPreview {
	t.Helper()
	var preview apicontract.RedoPreview
	getJSON(t, f.application, &f.admin, curationBase+"/redo/preview", &preview)
	return preview
}

func redoProgress(t *testing.T, f *curationFixture) *apicontract.RedoRun {
	t.Helper()
	var progress struct {
		Run *apicontract.RedoRun `json:"redo_run"`
	}
	expireProgressCache(t, f.application, &f.admin)
	getJSON(t, f.application, &f.admin, curationBase+"/progress", &progress)
	return progress.Run
}

func requireRedoStages(t *testing.T, run *apicontract.RedoRun, states ...string) {
	t.Helper()
	names := []string{"scan", "corrections", "query", "judgement"}
	if run.Reset != nil {
		names = append([]string{"backup", "reset"}, names...)
		if len(states) == 4 {
			states = append([]string{"done", "done"}, states...)
		}
	}
	if len(run.Stages) != len(names) || len(states) != len(names) {
		t.Fatalf("重扫阶段数量：%+v", run.Stages)
	}
	for i, stage := range run.Stages {
		if stage.Name != names[i] || stage.State != states[i] {
			t.Fatalf("阶段 %d 为 %+v，期望 %s/%s", i, stage, names[i], states[i])
		}
	}
}

func requireRedoAvailability(t *testing.T, availability apicontract.RedoAvailability, reason string) {
	t.Helper()
	if reason == "" && availability.Available && availability.Reason == nil {
		return
	}
	if reason != "" && !availability.Available && availability.Reason != nil && *availability.Reason == reason {
		return
	}
	t.Fatalf("可用性 %+v，期望停用原因 %q", availability, reason)
}

func waitRedoProgress(t *testing.T, f *curationFixture, id, state, stage string, ready func(*apicontract.RedoRun) bool) *apicontract.RedoRun {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		run := redoProgress(t, f)
		if run != nil && run.ID == id && run.State == state && run.Stage == stage && (ready == nil || ready(run)) {
			return run
		}
		if (run != nil && run.ID == id && run.FinishedAt != nil && state == "running") || time.Now().After(deadline) {
			t.Fatalf("等待重扫 %s 到 %s/%s，最近进度：%+v", id, state, stage, run)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func redoRemaining(run *apicontract.RedoRun, want int) bool {
	n := run.Stages[run.StageIndex].Remaining
	return n != nil && *n == want
}

func redoReason(reason string) func(*apicontract.RedoRun) bool {
	return func(run *apicontract.RedoRun) bool { return run.Reason != nil && *run.Reason == reason }
}

func requireRedoDone(t *testing.T, f *curationFixture, id string, skipped ...string) *apicontract.RedoRun {
	t.Helper()
	run := waitRedoProgress(t, f, id, "succeeded", "done", nil)
	if run.StageIndex != len(run.Stages) || run.FinishedAt == nil || run.Reason != nil || !slices.Equal(run.Skipped, skipped) {
		t.Fatalf("重扫完成响应 %+v，期望跳过 %v", run, skipped)
	}
	states := make([]string, len(run.Stages))
	for i, stage := range run.Stages {
		states[i] = "done"
		if slices.Contains(skipped, stage.Name) {
			states[i] = "skipped"
		}
		if stage.Remaining != nil && *stage.Remaining != 0 {
			t.Errorf("结束后 %s 仍有 %d 项", stage.Name, *stage.Remaining)
		}
	}
	requireRedoStages(t, run, states...)
	if p := redoPreview(t, f); p.Run != nil {
		t.Fatalf("终态仍出现在预览：%+v", p.Run)
	}
	return run
}

func holdRedoScanRoots(t *testing.T, app *integrationTestApplication) *sql.Tx {
	t.Helper()
	gate, err := app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	t.Cleanup(func() { _ = gate.Rollback() })
	_, err = gate.ExecContext(t.Context(), `LOCK TABLE library_roots IN ACCESS EXCLUSIVE MODE`)
	requireCurationOK(t, err)
	return gate
}

func testRedoRunStart(t *testing.T) {
	f := newCurationFixture(t, withPausedScanTimers)
	app := f.application
	f.enable(t)
	writeSyntheticTrack(t, filepath.Join(app.allowedRoot, "合成专辑", "01.flac"), 41,
		"ALBUM=合成专辑", "TITLE=合成曲目", "ARTIST=合成艺人", "TRACKNUMBER=1")
	if redoProgress(t, f) != nil || redoPreview(t, f).Run != nil {
		t.Fatal("空历史不应显示重扫运行")
	}

	gate := holdRedoScanRoots(t, app)
	ordinary := startScanFeedback(t, app, &f.admin)
	body := map[string]string{"mode": apicontract.RedoKeepSettled}
	key := uuid.New()
	requireAPIError(t, app.request(t, http.MethodPost, redoRunAPI, body, &f.ordinary, idempotencyHeader(key)), 403, "forbidden")
	requireAPIError(t, redoPost(t, f, redoRunAPI, key, body), 409, "scan_running")
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_redo_runs`)
	requireCurationOK(t, gate.Rollback())
	if state := waitForScanToFinish(t, app, ordinary); state != "succeeded" {
		t.Fatalf("普通扫描状态为 %s", state)
	}

	gate = holdRedoScanRoots(t, app)
	first := startRedoRun(t, f, apicontract.RedoKeepSettled, key)
	replay := redoRunResult(t, redoPost(t, f, redoRunAPI, key, body), 202)
	if !reflect.DeepEqual(replay, first) {
		t.Fatalf("首次响应 %+v，重放 %+v", first, replay)
	}
	otherMode := map[string]string{"mode": apicontract.RedoSettled}
	requireRedoConflict(t, redoPost(t, f, redoRunAPI, uuid.New(), otherMode), first)
	requireAPIError(t, redoPost(t, f, redoRunAPI, key, otherMode), 409, "idempotency_conflict")
	requireCurationOK(t, gate.Rollback())
	if state := waitForScanToFinish(t, app, redoScanID(t, f, first)); state != "succeeded" {
		t.Fatalf("首轮全量扫描状态为 %s", state)
	}
	terminal := cancelRedoRun(t, f, first.ID)
	if got := redoProgress(t, f); !reflect.DeepEqual(got, terminal) {
		t.Fatalf("进度没有返回首轮终态：%+v", got)
	}
	replay = redoRunResult(t, redoPost(t, f, redoRunAPI, key, body), 202)
	if !reflect.DeepEqual(replay, first) {
		t.Fatalf("结束后重放应保留首次响应：%+v", replay)
	}

	// 让较早结束的运行排在时间排序前面，检验进行中优先的规则。
	mustExec(t, app, `UPDATE curation_redo_runs SET started_at=now()+interval '1 hour' WHERE id=$1`, first.ID)
	gate = holdRedoScanRoots(t, app)
	second := startRedoRun(t, f, apicontract.RedoKeepSettled, uuid.New())
	for endpoint, got := range map[string]*apicontract.RedoRun{"progress": redoProgress(t, f), "preview": redoPreview(t, f).Run} {
		if !reflect.DeepEqual(got, second) {
			t.Fatalf("%s 没有优先显示进行中的运行：%+v", endpoint, got)
		}
	}

	commands := []struct {
		path, key string
		body      any
	}{
		{curationBase + "/corrections/redo", uuid.New(), nil},
		{curationBase + "/requery", uuid.New(), map[string]string{"scope": "all"}},
		{curationBase + "/judgements/redo", uuid.New(), map[string]string{"mode": "unsettled"}},
	}
	for _, command := range commands {
		requireRedoConflict(t, redoPost(t, f, command.path, command.key, command.body), second)
	}
	b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_redo_runs`)
	b3RequireCount(t, app, 3, `SELECT count(*) FROM scan_runs`)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_recheck_receipts WHERE request_key IN ($1,$2,$3)`, commands[0].key, commands[1].key, commands[2].key)
	mustExec(t, app, `UPDATE curation_redo_runs SET started_at=$2 WHERE id=$1`, first.ID, first.StartedAt)
	scan := redoScanID(t, f, second)
	terminal = cancelRedoRun(t, f, second.ID)
	if replay := cancelRedoRun(t, f, second.ID); !reflect.DeepEqual(replay, terminal) {
		t.Fatalf("重复取消应返回原终态：%+v", replay)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM scan_runs WHERE id=$1 AND cancel_requested_at IS NOT NULL`, scan)
	requireCurationOK(t, gate.Rollback())
	if status := waitForScanToFinish(t, app, scan); status != "canceled" {
		t.Fatalf("取消重扫后程序扫描为 %s", status)
	}
	if got := redoProgress(t, f); !reflect.DeepEqual(got, terminal) || redoPreview(t, f).Run != nil {
		t.Fatalf("结束后进度与预览未反映终态：进度 %+v", got)
	}
	for _, command := range commands {
		response := redoPost(t, f, command.path, command.key, command.body)
		if response.Code != 200 {
			t.Fatalf("%s 还未解除互斥：HTTP %d %s", command.path, response.Code, response.Body)
		}
	}
}

func requireRedoConflict(t *testing.T, response *httptest.ResponseRecorder, want *apicontract.RedoRun) {
	t.Helper()
	if response.Code != http.StatusConflict {
		t.Fatalf("运行互斥应返回 409：HTTP %d %s", response.Code, response.Body)
	}
	var result struct {
		Error struct {
			Code    string
			Details apicontract.RedoRunResult
		}
	}
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &result))
	if result.Error.Code != "redo_running" {
		t.Fatalf("运行互斥应返回 redo_running：%s", response.Body)
	}
	if run := result.Error.Details.Run; !reflect.DeepEqual(run, want) {
		t.Fatalf("冲突响应中的运行 %+v，期望 %+v", run, want)
	}
}

func testRedoRunScanEnds(t *testing.T) {
	for _, tc := range []struct{ state, reason string }{
		{"failed", "程序扫描失败"},
		{"canceled", "程序扫描已取消"},
		{"incomplete", "程序扫描不完整"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			f := newCurationFixture(t, withPausedScanTimers)
			app := f.application
			f.enable(t)
			release, _ := seedCorrectionRelease(t, app, f.rootID, "失败时保留的目录", "合成专辑")
			projectCorrections(t, app, release)
			mustExec(t, app, `UPDATE curation_correction_scopes SET status='done',finished_at=now()`)
			item := judgementRedoRow{id: uuid.New(), kind: "verify_name", target: release, status: "resolved", resolution: "undetermined"}
			item.insert(t, f, time.Now())

			var gate *sql.Tx
			switch tc.state {
			case "failed":
				// 让扫描器读取登记目录时收到实际的数据库错误。
				mustExec(t, app, `ALTER TABLE library_roots RENAME TO redo_unavailable_roots`)
			case "incomplete":
				requireCurationOK(t, os.Rename(app.allowedRoot, app.allowedRoot+"-moved"))
				t.Cleanup(func() { requireCurationOK(t, os.Rename(app.allowedRoot+"-moved", app.allowedRoot)) })
			case "canceled":
				gate = holdRedoScanRoots(t, app)
			}
			run := startRedoRun(t, f, apicontract.RedoKeepSettled, uuid.New())
			scan := redoScanID(t, f, run)
			if gate != nil {
				response := app.request(t, http.MethodPost, "/api/v1/scans/"+scan+"/cancel", nil, &f.admin, nil)
				if response.Code != http.StatusAccepted {
					t.Fatalf("取消程序扫描：HTTP %d %s", response.Code, response.Body)
				}
				requireCurationOK(t, gate.Rollback())
			}
			if got := waitForScanToFinish(t, app, scan); got != tc.state {
				t.Fatalf("程序扫描为 %s，期望 %s", got, tc.state)
			}
			if tc.state == "failed" {
				mustExec(t, app, `ALTER TABLE redo_unavailable_roots RENAME TO library_roots`)
			}
			failed := waitRedoProgress(t, f, run.ID, "failed", "scan", nil)
			if !redoReason(tc.reason)(failed) || failed.StageIndex != 0 || failed.FinishedAt == nil || len(failed.Skipped) != 0 {
				t.Fatalf("重扫失败应保存扫描原因 %q：%+v", tc.reason, failed)
			}
			requireRedoStages(t, failed, "running", "pending", "pending", "pending")
			requireNoRedoQueue(t, f, run.ID)
		})
	}
}

func requireNoRedoQueue(t *testing.T, f *curationFixture, id string) {
	t.Helper()
	app := f.application
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_correction_scopes WHERE redo_requested_at IS NOT NULL`)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_work_states WHERE redo_requested_at IS NOT NULL`)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_pending_items WHERE evidence#>>'{redo,run}'=$1 OR evidence->>'redo_run'=$1`, id)
}
