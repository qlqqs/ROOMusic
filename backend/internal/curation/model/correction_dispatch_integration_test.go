package model

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type correctionDispatchTrace struct{ conflictReads atomic.Int32 }

func (trace *correctionDispatchTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "target_keys") && strings.Contains(data.SQL, "artist_effective_credits") {
		trace.conflictReads.Add(1)
	}
	return ctx
}

func (*correctionDispatchTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {
}

type correctionDispatchLauncher struct {
	Launcher
	entered chan []curation.FillItem
	reason  string
}

func (correctionDispatchLauncher) OnSettingsChanged(func()) {}

func (l correctionDispatchLauncher) Availability(context.Context, string, string) (Configuration, error) {
	return Configuration{Model: "合成模型", Key: "合成端点", ModelKey: "合成模型键", Reason: l.reason}, nil
}

func (l correctionDispatchLauncher) CorrectionText(ctx context.Context, _, _ string, _, _ int64, _ func(int64) int64, items []curation.FillItem) (CorrectionReply, error) {
	l.entered <- items
	<-ctx.Done()
	return CorrectionReply{}, ctx.Err()
}

func TestPostgreSQLCorrectionQueueDispatchSkipsPrimaryCreditConflictKeys(t *testing.T) {
	t.Run("仅修正的文本模型", func(t *testing.T) {
		testCorrectionDispatchConflictKeys(t, "tool_unsupported_override")
	})
	t.Run("普通模型且仅修正就绪", func(t *testing.T) {
		testCorrectionDispatchConflictKeys(t, "")
	})
}

func testCorrectionDispatchConflictKeys(t *testing.T, reason string) {
	t.Helper()
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "correction_dispatch_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	admin, root, group, release, medium, track, pending := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	dir := t.TempDir()
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'correction-dispatch','test-only','admin')`, admin)
	exec(`INSERT INTO library_roots(id,path) VALUES($1,$2)`, root, dir)
	exec(`UPDATE curation_settings SET enabled=true,enabled_by=$1,enabled_at=now(),model_concurrency=2 WHERE id=1`, admin)
	exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
	exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_kind)
 VALUES($1,$2,'合成发行','合成艺人',$3,'待修正目录','ordinary_directory')`, release, group, root)
	exec(`INSERT INTO media(id,release_id,position,title) VALUES($1,$2,1,'合成碟')`, medium, release)
	exec(`INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at,source_kind)
 VALUES($1,$2,1,'合成曲','合成艺人',$3,'待修正目录/合成曲.flac','present',now(),'physical')`, track, medium, root)
	exec(`INSERT INTO release_field_decisions(release_id,field_key,selected_source,confidence,action,rule_id,candidates,reason)
 VALUES($1,'label','tag','low','uncertain_apply','fixture','["合成甲","合成乙"]','tied_candidates')`, release)
	exec(`INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,evidence)
 VALUES($1,'release',$2,'local_cleanup','waiting_model',1,'fixture','{}')`, pending, release)
	if reason == "" {
		exec(`UPDATE curation_pending_items SET next_attempt_at=now()+interval '1 day' WHERE id=$1`, pending)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := curation.ProjectCorrectionScopes(ctx, tx, []string{release}, nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	trace := &correctionDispatchTrace{}
	var tracedConfig *pgx.ConnConfig
	err = conn.Raw(func(raw any) error {
		tracedConfig = raw.(*stdlib.Conn).Conn().Config().Copy()
		tracedConfig.Tracer = trace
		return nil
	})
	closeErr := conn.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("拷贝测试库连接配置失败：%v，%v", err, closeErr)
	}
	tracedDB := stdlib.OpenDB(*tracedConfig)
	defer tracedDB.Close()
	writer := curation.NewWriter(tracedDB, dir, nil)
	launcher := correctionDispatchLauncher{entered: make(chan []curation.FillItem, 1), reason: reason}
	scheduler := NewScheduler(tracedDB, writer, curation.NewSources(tracedDB), launcher, nil, Options{})
	defer func() {
		cancel()
		scheduler.workers.Wait()
	}()
	for _, layer := range []struct {
		name            string
		enabled, paused bool
	}{
		{"关闭", false, false},
		{"暂停", true, true},
	} {
		t.Run(layer.name, func(t *testing.T) {
			exec(`UPDATE curation_settings SET correction_enabled=$1,correction_paused=$2 WHERE id=1`, layer.enabled, layer.paused)
			conditions, _, err := scheduler.modelConditions(ctx, true, true)
			if err != nil || conditions.settings.CorrectionEnabled != layer.enabled || conditions.settings.CorrectionPaused != layer.paused ||
				conditions.correctionsOnly != (reason != "") {
				t.Fatalf("派活条件修正=%t/%t、仅修正=%t，期望 %t/%t、%t，错误 %v",
					conditions.settings.CorrectionEnabled, conditions.settings.CorrectionPaused, conditions.correctionsOnly,
					layer.enabled, layer.paused, reason != "", err)
			}
			if dispatched, err := scheduler.dispatch(ctx); err != nil || dispatched {
				t.Fatalf("修正%s时派活=%t，期望 false，错误 %v", layer.name, dispatched, err)
			}
		})
	}
	exec(`UPDATE curation_settings SET correction_enabled=true,correction_paused=false WHERE id=1`)
	if reason == "" {
		testModelLayerReadyKinds(t, scheduler, exec, admin, release, pending)
	}
	// 已运行的另一个修正占一槽；有占用键时普通派活会查询主署名冲突。
	scheduler.active[&modelWork{config: "合成端点"}] = []string{"artist/" + uuid.New()}
	dispatched, err := scheduler.dispatch(ctx)
	if err != nil || !dispatched {
		t.Fatalf("修正派活失败，实际 %t，错误 %v", dispatched, err)
	}
	select {
	case items := <-launcher.entered:
		if len(items) != 1 || len(items[0].Releases) != 1 || items[0].Releases[0].ID != release {
			t.Fatalf("派发的修正范围不符：%+v", items)
		}
	case <-ctx.Done():
		t.Fatal("修正未送入合成模型")
	}
	if n := trace.conflictReads.Load(); n != 0 {
		t.Fatalf("修正阶段计算了 %d 次主署名冲突键", n)
	}
}

func testModelLayerReadyKinds(t *testing.T, scheduler *Scheduler, exec func(string, ...any), admin, release, local string) {
	t.Helper()
	ctx, now := t.Context(), scheduler.options.Now()
	check := func(t *testing.T, want TaskKind) {
		t.Helper()
		conditions, _, err := scheduler.modelConditions(ctx, true, true)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := scheduler.nextKind(ctx, now, conditions, []string{}); err != nil || got != want {
			t.Fatalf("待领取种类 = %q，期望 %q，错误 %v", got, want, err)
		}
	}
	exec(`UPDATE curation_pending_items SET next_attempt_at=NULL WHERE id=$1`, local)
	check(t, LocalCleanup)
	exec(`UPDATE curation_pending_items SET next_attempt_at=now()+interval '1 day' WHERE id=$1`, local)
	operation := uuid.New()
	exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id)
 VALUES($1,$2,'release_auto_correction','release',$3,gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture')`, operation, admin, release)
	for _, tc := range []struct {
		pending string
		kind    TaskKind
	}{
		{"verify_name", VerifyEvidence},
		{"rejudge", Rejudge},
	} {
		if !t.Run(tc.pending, func(t *testing.T) {
			id := uuid.New()
			exec(`INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,evidence)
 VALUES($1,'release',$2,$3,'waiting_model',1,'fixture',jsonb_build_object('operation_id',$4::text))`, id, release, tc.pending, operation)
			defer exec(`DELETE FROM curation_pending_items WHERE id=$1`, id)
			exec(`UPDATE curation_settings SET judgement_enabled=false,judgement_paused=false WHERE id=1`)
			check(t, "")
			exec(`UPDATE curation_settings SET judgement_enabled=true,judgement_paused=true WHERE id=1`)
			check(t, "")
			exec(`UPDATE curation_settings SET judgement_paused=false WHERE id=1`)
			check(t, tc.kind)
		}) {
			return
		}
	}
}
