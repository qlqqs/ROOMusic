package app

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type freshBackupRunner func(context.Context, backup.Command) error

func (run freshBackupRunner) Run(ctx context.Context, cmd backup.Command) error {
	if filepath.Base(cmd.Path) == "pg_dump" && len(cmd.Args) > 1 {
		if err := run(ctx, cmd); err != nil {
			return err
		}
	}
	return (c9BackupRunner{}).Run(ctx, cmd)
}

func freshTestBackup(t *testing.T, run freshBackupRunner) Option {
	t.Helper()
	return WithBackups(backup.NewService(config.Backup{Directory: t.TempDir(), DatabaseURL: "postgres://localhost/synthetic"}, nil,
		backup.WithRunner(run), backup.WithDatabaseAccess(c9BackupDatabase{}),
		backup.WithClock(func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) })))
}

func freshReleaseEdit(t *testing.T, f *curationFixture, id, title string) *httptest.ResponseRecorder {
	t.Helper()
	revision := int(decodeJSONMap(t, f.application.request(t, http.MethodGet, "/api/v1/releases/"+id, nil, &f.admin, nil))["revision"].(float64))
	return f.application.request(t, http.MethodPatch, "/api/v1/releases/"+id+"/corrections",
		correctionBody(revision, map[string]any{"title": setChange(title)}), &f.admin, idempotencyHeader(uuid.New()))
}

func freshResetGate(t *testing.T, f *curationFixture) *sql.Tx {
	t.Helper()
	gate, err := f.application.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	t.Cleanup(func() { _ = gate.Rollback() })
	requireCurationOK(t, governance.LockCatalogWrites(t.Context(), gate))
	return gate
}

func seedFreshNonRevertible(t *testing.T, f *curationFixture, n int) string {
	t.Helper()
	target := uuid.New()
	mustExec(t, f.application, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		SELECT gen_random_uuid(),$1,'artist_split','artist',$2,gen_random_uuid(),'synthetic',1,2,'{}'::jsonb,'{}'::jsonb,'{}'::jsonb,'synthetic'
		FROM generate_series(1,$3)`, f.admin.id, target, n)
	return target
}

func requireFreshSplitFailures(t *testing.T, run *apicontract.RedoRun, count int) {
	t.Helper()
	if run.Reset == nil || !slices.Contains(run.Reset.Failed, apicontract.RedoResetFailure{Type: "artist_split", Code: "not_revertible", Count: count}) {
		t.Fatalf("应记录 %d 条不可单独撤销的艺人拆分：%+v", count, run.Reset)
	}
}

func seedFreshStewardPlan(t *testing.T, f *curationFixture, operation string) string {
	t.Helper()
	return programString(t, f.application, `WITH conversation AS (
		INSERT INTO steward_conversations(id,user_id,title,model,mode)
		VALUES(gen_random_uuid(),$1,'合成修正会话','fixture-model','steward') RETURNING id
	), message AS (
		INSERT INTO steward_messages(id,conversation_id,sequence,role,content)
		SELECT gen_random_uuid(),id,1,'assistant','[]' FROM conversation RETURNING id
	), tool_call AS (
		INSERT INTO steward_tool_calls(id,message_id,position,tool_name,input,status)
		SELECT gen_random_uuid(),id,0,'correct_release','{}','succeeded' FROM message RETURNING id,tool_name,idempotency_key
	), plan AS (
		INSERT INTO steward_plans(id,conversation_id,user_id,status,digest,expires_at)
		SELECT gen_random_uuid(),id,$1,'applied','synthetic',now()+interval '1 day' FROM conversation RETURNING id
	)
	INSERT INTO steward_plan_items(id,plan_id,tool_call_id,position,tool_name,input,preview,revertible,idempotency_key,decision,result,operation_id)
	SELECT gen_random_uuid(),plan.id,tool_call.id,0,tool_name,'{}','{}',true,idempotency_key,'accepted','{"status":"applied"}',$2
	FROM plan CROSS JOIN tool_call RETURNING id`, f.admin.id, operation)
}

func TestPostgreSQLFreshRedoBackupFailure(t *testing.T) {
	called := make(chan struct{})
	releaseBackup := make(chan struct{})
	f := newCurationFixture(t, freshTestBackup(t, func(ctx context.Context, _ backup.Command) error {
		close(called)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-releaseBackup:
			return errors.New("合成备份命令失败")
		}
	}))
	f.enable(t)
	requireStewardAPIStatus(t, freshReleaseEdit(t, f, f.a, "备份时保留的人工标题"), http.StatusOK)
	run := startRedoRun(t, f, apicontract.RedoSettled, uuid.New())
	select {
	case <-called:
	case <-time.After(10 * time.Second):
		t.Fatal("未调用备份命令")
	}
	requireAPIError(t, freshReleaseEdit(t, f, f.a, "备份阶段禁止改名"), 409, "redo_running")
	close(releaseBackup)
	failed := waitRedoProgress(t, f, run.ID, "failed", "backup", nil)
	if failed.Reason == nil || failed.BackupName != nil || failed.Reset.Reverted != 0 {
		t.Fatalf("备份失败状态错误：%+v", failed)
	}
	requireRedoStages(t, failed, "running", "pending", "pending", "pending", "pending", "pending")
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations WHERE operation_type='revert'`)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='备份时保留的人工标题'`, f.a)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM scan_runs`)
}

func restartFreshRedo(t *testing.T, app *integrationTestApplication) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	restarted := New(ctx, config.Server{DataDirectory: app.dataDirectory, InsightsDisabled: true}, app.database,
		testFrontend(), slog.New(slog.NewTextHandler(io.Discard, nil)), withPausedScanTimers, redoTestBackup(t), func(o *options) {
			o.pauseCatalogMaintenance = true
			o.disableModel = true
		}, WithCurationProgram(true, program.Options{PollInterval: 100 * time.Millisecond, ScanInterval: 100 * time.Millisecond}))
	t.Cleanup(func() {
		stop()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, join := range []func(context.Context) error{restarted.WaitForScanScheduler, restarted.WaitForScans,
			restarted.WaitForCurationProgram, restarted.WaitForCatalogMaintenance, restarted.WaitForZones, restarted.ShutdownSteward} {
			if err := join(ctx); err != nil {
				t.Error(err)
			}
		}
	})
	app.handler = restarted.Handler()
}

func TestPostgreSQLFreshRedoResetCheckpoint(t *testing.T) {
	for _, action := range []string{"cancel", "restart"} {
		t.Run(action, func(t *testing.T) {
			f := newCurationFixture(t, withPausedScanTimers, redoTestBackup(t))
			app := f.application
			f.enable(t)
			for _, source := range []string{"musicbrainz", "coverartarchive", "lrclib"} {
				requireStewardAPIStatus(t, f.application.request(t, http.MethodPut, curationBase+"/sources/"+source,
					map[string]bool{"enabled": false}, &f.admin, nil), http.StatusOK)
			}
			writeSyntheticTrack(t, filepath.Join(f.application.allowedRoot, "合成续跑专辑", "01.flac"), 73,
				"ALBUM=合成续跑专辑", "ARTIST=合成艺人", "TITLE=合成续跑曲目", "TRACKNUMBER=1")
			oldEdit := f.apply(t, f.b, "synthetic", "", map[string]any{"year": 2040})
			oldUndo := f.undo(t, oldEdit)["operation_id"].(string)
			requireStewardAPIStatus(t, freshReleaseEdit(t, f, f.a, "第二批撤销的人工标题"), http.StatusOK)
			seedFreshNonRevertible(t, f, 49)
			firstEdit := freshReleaseEdit(t, f, f.b, "第一批撤销的人工标题")
			requireStewardAPIStatus(t, firstEdit, http.StatusOK)
			planItem := seedFreshStewardPlan(t, f, decodeJSONMap(t, firstEdit)["operation_id"].(string))

			// 第一批先提交，第二批在撤销触及发行行之前卡住。
			gate, err := f.application.database.BeginTx(t.Context(), nil)
			requireCurationOK(t, err)
			defer gate.Rollback()
			_, err = gate.ExecContext(t.Context(), `SELECT id FROM releases WHERE id=$1 FOR UPDATE`, f.a)
			requireCurationOK(t, err)
			run := startRedoRun(t, f, apicontract.RedoSettled, uuid.New())
			checkpoint := waitRedoProgress(t, f, run.ID, "running", "reset", func(current *apicontract.RedoRun) bool {
				return redoRemaining(current, 1)
			})
			requireFreshSplitFailures(t, checkpoint, 49)
			if checkpoint.Reset.Reverted != 1 || checkpoint.BackupName == nil {
				t.Fatalf("撤销批次未保存进度：%+v", checkpoint)
			}
			b3RequireCount(t, app, 1, `SELECT count(*) FROM operations WHERE operation_type='revert' AND batch_id=$1`, run.ID)
			requireAPIError(t, freshReleaseEdit(t, f, f.b, "撤销期间禁止改名"), 409, "redo_running")
			// 停止推进器后释放第二批的锁，保留真实已提交的批次。
			f.application.shutdown()
			requireCurationOK(t, f.application.app.WaitForCurationProgram(t.Context()))
			requireCurationOK(t, gate.Rollback())
			if action == "cancel" {
				canceled := cancelRedoRun(t, f, run.ID)
				requireRedoStages(t, canceled, "done", "running", "pending", "pending", "pending", "pending")
				restartFreshRedo(t, f.application)
				b3RequireCount(t, f.application, 0, `SELECT count(*) FROM scan_runs`)
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='第二批撤销的人工标题'`, f.a)
				return
			}
			// 截止时间已固定，插入一条合成操作检验清扫边界。
			lateTarget := seedFreshNonRevertible(t, f, 1)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM operations o JOIN curation_redo_runs r ON r.id=$1
				WHERE o.target_id=$2 AND o.created_at>r.stage_stamp`, run.ID, lateTarget)
			restartFreshRedo(t, f.application)
			after := requireRedoDone(t, f, run.ID, "corrections", "query", "judgement")
			requireFreshSplitFailures(t, after, 49)
			if after.Reset.Reverted != 2 || after.BackupName == nil || *after.BackupName != *checkpoint.BackupName {
				t.Fatalf("重启未从已保存的批次续跑：%+v", after)
			}
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_redo_runs WHERE id=$1 AND reset->>'swept_through' IS NOT NULL`, run.ID)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM operations o JOIN curation_redo_runs r ON r.id=$1
				WHERE o.created_at<=(r.reset->>'swept_through')::timestamptz OR o.batch_id=r.id OR o.id IN ($2,$3)`, run.ID, oldEdit, oldUndo)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM operations WHERE target_id=$1 AND operation_type='artist_split'`, lateTarget)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM steward_plan_items i
				JOIN steward_plans p ON p.id=i.plan_id JOIN steward_conversations c ON c.id=p.conversation_id
				WHERE i.id=$1 AND i.operation_id IS NULL AND i.decision='accepted' AND i.result='{"status":"applied"}'::jsonb
				AND p.status='applied' AND c.title='合成修正会话'`, planItem)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_corrections`)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM scan_runs WHERE status='succeeded' AND scan_mode='full'`)

			newRelease, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{
				title: "首次重做后添加的发行", artist: "合成艺人", tracks: []string{"present"},
			})
			newEdit := freshReleaseEdit(t, f, newRelease, "首次重做后的人工标题")
			requireStewardAPIStatus(t, newEdit, http.StatusOK)
			newOperation := decodeJSONMap(t, newEdit)["operation_id"].(string)
			second := startRedoRun(t, f, apicontract.RedoSettled, uuid.New())
			secondDone := requireRedoDone(t, f, second.ID, "corrections", "query", "judgement")
			requireFreshSplitFailures(t, secondDone, 1)
			if secondDone.Reset.Reverted != 1 || len(secondDone.Reset.Failed) != 1 {
				t.Fatalf("第二次重做应只处理首次清扫截止时间后的两条操作：%+v", secondDone.Reset)
			}
			b3RequireCount(t, app, 0, `SELECT count(*) FROM operations WHERE target_id=$1 OR batch_id=$2 OR id=$3`, lateTarget, second.ID, newOperation)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM release_corrections`)
		})
	}
}

func TestPostgreSQLFreshRedoWriteGate(t *testing.T) {
	for _, mode := range []string{apicontract.RedoKeepSettled, apicontract.RedoSettled} {
		t.Run(mode, func(t *testing.T) {
			f := newRedoStageFixture(t, 2, nil, nil)
			mergePath := "/api/v1/releases/" + f.releases[0] + "/merge"
			var preview map[string]any
			getJSON(t, f.application, &f.admin, mergePath+"-preview?source="+f.releases[1], &preview)
			if mode == apicontract.RedoSettled {
				// 锁住第一条待撤销操作，确认合法并入命令在 reset 期间仍返回闸门错误。
				requireStewardAPIStatus(t, freshReleaseEdit(t, f.curationFixture, f.releases[0], "撤销前人工标题"), http.StatusOK)
				gate := freshResetGate(t, f.curationFixture)
				run := startRedoRun(t, f.curationFixture, mode, uuid.New())
				waitRedoProgress(t, f.curationFixture, run.ID, "running", "reset", nil)
				response := redoPost(t, f.curationFixture, mergePath, uuid.New(), map[string]any{"source_release_id": f.releases[1], "token": preview["token"]})
				requireAPIError(t, response, 409, "redo_running")
				requireCurationOK(t, gate.Rollback())
				waitRedoProgress(t, f.curationFixture, run.ID, "running", "scan", redoReason("等待程序整理完成一轮"))
				f.musicBrainz(t, true)
				f.finishProgramPass(t, run)
				waitRedoProgress(t, f.curationFixture, run.ID, "running", "query", nil)
				requireAPIError(t, freshReleaseEdit(t, f.curationFixture, f.releases[0], "查询期间禁止改名"), 409, "redo_running")
				cancelRedoRun(t, f.curationFixture, run.ID)
				return
			}
			run := f.startAndWaitForScan(t, mode)
			requireStewardAPIStatus(t, freshReleaseEdit(t, f.curationFixture, f.releases[0], "保留已确定结果时允许改名"), http.StatusOK)
			cancelRedoRun(t, f.curationFixture, run.ID)
		})
	}
}

// 重做撤销旧对应时，其中一首已被扫描清掉：照常走完，不留下指向它的忽略记录。
func TestPostgreSQLFreshRedoCleanedTrackLinks(t *testing.T) {
	f := newCurationFixture(t, withPausedScanTimers, redoTestBackup(t),
		WithCurationProgram(true, program.Options{PollInterval: 100 * time.Millisecond, ScanInterval: 100 * time.Millisecond}))
	app := f.application
	f.enable(t)
	for _, source := range []string{"musicbrainz", "coverartarchive", "lrclib"} {
		requireStewardAPIStatus(t, app.request(t, http.MethodPut, curationBase+"/sources/"+source,
			map[string]bool{"enabled": false}, &f.admin, nil), http.StatusOK)
	}
	const title = "重做前清掉一首"
	writeLinkAlbum(t, app, title, 120, 3)
	runScan(t, app, &f.admin)
	album := readLinkAlbum(t, app, title)
	op := curationCApplyLinks(t, f, curationCLinkRequest(album.release, "", album.allLinks()...)).OperationID
	album.replaceFirst(t)
	runScan(t, app, &f.admin)
	album.requireFirstCleaned(t, app)

	run := startRedoRun(t, f, apicontract.RedoSettled, uuid.New())
	done := requireRedoDone(t, f, run.ID, "corrections", "query", "judgement")
	if done.Reset == nil || done.Reset.Reverted < 1 || len(done.Reset.Failed) != 0 {
		t.Fatalf("撤销结果=%+v，期望旧对应撤销成功", done.Reset)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM operations WHERE id=$1 OR reverts_operation_id=$1`, op)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE object_id=$1 OR object_id=$2 OR object_id=ANY($3::uuid[])`,
		album.release, album.group, album.tracks)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_suppressions`)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM tracks WHERE id=ANY($1::uuid[]) AND source_status='present'`, album.tracks)
}
