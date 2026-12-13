package model

import (
	"context"
	"fmt"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type requestBudgetLauncher struct {
	curationRuleEstimateLauncher
	window int64
}

func (l *requestBudgetLauncher) Availability(context.Context, string, string) (Configuration, error) {
	return Configuration{Key: "synthetic-config", Model: "synthetic-main", Window: l.window}, nil
}

func TestPostgreSQLStopLongInputsBudgetSnapshot(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "curation_request_budget_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(t *testing.T, query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	writer := curation.NewWriter(db, "", nil)
	launcher := &requestBudgetLauncher{curationRuleEstimateLauncher: curationRuleEstimateLauncher{size: 29000}}
	scheduler := &Scheduler{db: db, writer: writer, launcher: launcher}
	if _, err := writer.SyncModelConfig(ctx, "synthetic-config", "synthetic-model"); err != nil {
		t.Fatal(err)
	}
	root := uuid.New()
	exec(t, `INSERT INTO library_roots(id,path) VALUES($1,'/synthetic-request-budget')`, root)
	for _, tc := range []struct {
		name, model            string
		setting, window, reply int64
		wantBudget             int64
		wantStatus             string
	}{
		{"发送设置变化", "", 24000, 32768, 0, 24000, "shelved"},
		{"回复上限变化", "", 272000, 32768, 2048, 30720, "waiting_model"},
		{"整理模型变化", "synthetic-override", 272000, 32768, 0, 28672, "shelved"},
		{"同一配置键的窗口变化", "", 272000, 65536, 0, 57344, "waiting_model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec(t, `UPDATE curation_settings SET max_request_tokens=272000,max_output_tokens=NULL,model='' WHERE id=1`)
			launcher.window = 32768
			group, release, pending := uuid.New(), uuid.New(), uuid.New()
			exec(t, `INSERT INTO release_groups(id) VALUES($1)`, group)
			exec(t, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_kind)
				VALUES($1,$2,'合成发行','合成艺人',$3,$1::uuid::text,'ordinary_directory')`, release, group, root)
			exec(t, `INSERT INTO curation_pending_items(id,target_type,target_id,kind,status,rule_version,input_digest,evidence)
				VALUES($1,'release',$2,'local_cleanup','waiting_model',1,'synthetic','{}')`, pending, release)
			item, err := writer.PendingItem(ctx, pending)
			if err != nil {
				t.Fatal(err)
			}
			work := modelWork{actor: "synthetic-admin", config: "synthetic-config", items: []curation.PendingItem{item},
				budget: 28672, queueKind: string(localQueue),
				snapshot: curation.RequestBudgetSnapshot{Setting: 272000, Window: launcher.window}}
			// 任务已取得快照，停项事务尚未开始。配置键刻意保持固定。
			exec(t, `UPDATE curation_settings SET max_request_tokens=$1,max_output_tokens=NULLIF($2::bigint,0),model=$3 WHERE id=1`,
				tc.setting, tc.reply, tc.model)
			launcher.window = tc.window
			if ready, err := scheduler.prepareBatch(ctx, &work); err != nil || len(ready) != 0 {
				t.Fatalf("旧预算准备结果 %d，错误 %v", len(ready), err)
			}
			got, err := writer.PendingItem(ctx, pending)
			if err != nil || got.Status != "waiting_model" || got.ShelvedReason != nil || !got.UpdatedAt.Equal(item.UpdatedAt) {
				t.Fatalf("旧快照修改了待定项：%+v，错误 %v", got, err)
			}

			settings, err := writer.Settings(ctx)
			if err != nil {
				t.Fatal(err)
			}
			config, err := launcher.Availability(ctx, work.actor, settings.Model)
			if err != nil {
				t.Fatal(err)
			}
			work.snapshot = curation.RequestBudgetSnapshot{Setting: settings.MaxRequestTokens, ReplyLimit: settings.RequestOutputLimit(), Model: settings.Model, Window: config.Window}
			work.budget, _ = curation.EffectiveRequestBudget(work.snapshot.Setting, work.snapshot.Window, work.snapshot.ReplyLimit)
			ready, err := scheduler.prepareBatch(ctx, &work)
			if err != nil || work.budget != tc.wantBudget {
				t.Fatalf("新预算 %d，期望 %d，错误 %v", work.budget, tc.wantBudget, err)
			}
			got, err = writer.PendingItem(ctx, pending)
			if err != nil || got.Status != tc.wantStatus {
				t.Fatalf("重判状态 %q，期望 %q，错误 %v", got.Status, tc.wantStatus, err)
			}
			if tc.wantStatus == "shelved" {
				want := fmt.Sprintf("内容超过单次发送上限（%d token）", tc.wantBudget)
				if len(ready) != 0 || got.ShelvedReason == nil || *got.ShelvedReason != want {
					t.Fatalf("重判停项原因 %v，期望 %q，可发送项 %d", got.ShelvedReason, want, len(ready))
				}
			} else if len(ready) != 1 || ready[0].ID != item.ID {
				t.Fatalf("新预算应可发送原待定项：%+v", ready)
			}
		})
	}
}
