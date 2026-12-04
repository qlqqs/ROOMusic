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

func seedFreshNonRevertible(t *testing.T, f *curationFixture, n int) {
	t.Helper()
	mustExec(t, f.application, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		SELECT gen_random_uuid(),$1,'artist_split','artist',$2,gen_random_uuid(),'synthetic',1,2,'{}'::jsonb,'{}'::jsonb,'{}'::jsonb,'synthetic'
		FROM generate_series(1,$3)`, f.admin.id, uuid.New(), n)
}

func requireFreshSplitFailures(t *testing.T, run *apicontract.RedoRun, count int) {
	t.Helper()
	if run.Reset == nil || !slices.Contains(run.Reset.Failed, apicontract.RedoResetFailure{Type: "artist_split", Code: "not_revertible", Count: count}) {
		t.Fatalf("应记录 %d 条不可单独撤销的艺人拆分：%+v", count, run.Reset)
	}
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
		testFrontend(), slog.New(slog.NewTextHandler(io.Discard, nil)), withPausedScanTimers, func(o *options) {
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
			f.enable(t)
			for _, source := range []string{"musicbrainz", "coverartarchive", "lrclib"} {
				requireStewardAPIStatus(t, f.application.request(t, http.MethodPut, curationBase+"/sources/"+source,
					map[string]bool{"enabled": false}, &f.admin, nil), http.StatusOK)
			}
			writeSyntheticTrack(t, filepath.Join(f.application.allowedRoot, "合成续跑专辑", "01.flac"), 73,
				"ALBUM=合成续跑专辑", "ARTIST=合成艺人", "TITLE=合成续跑曲目", "TRACKNUMBER=1")
			requireStewardAPIStatus(t, freshReleaseEdit(t, f, f.a, "第二批撤销的人工标题"), http.StatusOK)
			seedFreshNonRevertible(t, f, 49)
			requireStewardAPIStatus(t, freshReleaseEdit(t, f, f.b, "第一批撤销的人工标题"), http.StatusOK)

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
			restartFreshRedo(t, f.application)
			after := requireRedoDone(t, f, run.ID, "corrections", "query", "judgement")
			requireFreshSplitFailures(t, after, 49)
			if after.Reset.Reverted != 2 || after.BackupName == nil || *after.BackupName != *checkpoint.BackupName {
				t.Fatalf("重启未从已保存的批次续跑：%+v", after)
			}
			b3RequireCount(t, f.application, 2, `SELECT count(*) FROM operations WHERE operation_type='revert' AND batch_id=$1`, run.ID)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_corrections`)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM scan_runs WHERE status='succeeded' AND scan_mode='full'`)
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
