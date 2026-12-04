package app

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLCurationBackgroundCacheUsage(t *testing.T) {
	f := newSchedulerFixture(t)
	f.update(t, "PUT", stewardBase+"/settings", map[string]string{"endpoint": f.endpoint, "protocol": string(provider.ProtocolMessages), "model": "test-main"})
	const usage = `{"input_tokens":6,"cache_read_input_tokens":8,"cache_creation_input_tokens":3}`
	day := f.clock.options().Now().Format(time.DateOnly)
	chat := f.startChat(t)
	f.next(t, false).reply <- fillCacheFrames(t, provider.ProtocolMessages, false, "合成回复", usage)
	finishSchedulerChat(t, chat)
	if got := f.progress(t).Today; got != (curation.ModelUsage{Date: day}) {
		t.Fatalf("普通管家对话的缓存用量进入了整理进度：%+v", got)
	}

	item := f.verification(t, f.a)
	f.enable(t)
	request := f.next(t, false)
	answer := answerJSON(t, map[string][]curation.VerificationInput{
		"items": {{ItemID: item.ID, Verdict: "keep", Reason: "合成本地证据不足"}},
	})
	request.reply <- fillCacheFrames(t, provider.ProtocolMessages, false, string(answer), usage)
	modelWaitResolution(t, f, item.ID, "kept")
	var progress struct {
		Model struct {
			Today map[string]any `json:"today"`
		} `json:"model"`
	}
	getJSON(t, f.application, &f.admin, curationBase+"/progress", &progress)
	want := map[string]any{"date": day, "input_tokens": float64(17), "output_tokens": float64(5), "cached_input_tokens": float64(8), "cache_write_tokens": float64(3)}
	for key, value := range want {
		if got := progress.Model.Today[key]; got != value {
			t.Errorf("整理进度 model.today.%s = %v，期望 %v", key, got, value)
		}
	}
}

func TestPostgreSQLCurationModelDailyLimit(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	chat := f.startChat(t)
	f.next(t, false).complete(t)
	finishSchedulerChat(t, chat)
	if usage := f.progress(t).Today; usage.InputTokens != 0 || usage.OutputTokens != 0 {
		t.Fatalf("普通对话被计入整理用量 %+v", usage)
	}

	item := f.verification(t, f.a)
	const highInput = 120001
	const limit = highInput + 7
	f.update(t, "PUT", curationBase+"/settings", map[string]any{"enabled": true, "daily_token_limit": limit, "model_concurrency": 1})
	first := f.next(t, false)
	second := f.verification(t, f.b)
	first.inputTokens = highInput
	first.keepName(t, item.ID, "达到额度前已领取的核对")
	modelWaitResolution(t, f, item.ID, "kept")
	if usage := f.progress(t).Today; usage.InputTokens != highInput || usage.OutputTokens != 7 {
		t.Fatalf("主模型用量 %+v", usage)
	}
	checkpoint, err := f.writer.BeforeModelItem(t.Context(), f.admin.id, f.clock.options().Now())
	requireCurationOK(t, err)
	nextDay := f.clock.options().Now().Add(24 * time.Hour)
	if checkpoint.Reason != "limit_reached" || checkpoint.RetryAt == nil || !checkpoint.RetryAt.Equal(nextDay) {
		t.Fatalf("达到上限后下一项应等到次日：%+v", checkpoint)
	}

	schedulerWait(t, "当前项完成后停在日限", func() bool {
		p := f.progress(t)
		return p.State == "limit_reached" && p.Running == 0
	})
	if got := f.item(t, item.ID); got.Resolution == nil || *got.Resolution != "kept" {
		t.Fatalf("达到上限后已开始的项未能写入：%+v", got)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE target_id=$1 AND id=$2 AND resolution='kept'`, item.TargetID, item.ID)
	if got := f.item(t, second.ID); got.Status != "waiting_model" || got.ConversationID != "" || got.Attempts != 0 {
		t.Fatalf("下一项应原样留在队列：%+v", got)
	}
	got := f.progress(t)
	if got.Today.InputTokens != highInput || got.Today.OutputTokens != 7 || got.Today.Date != "2026-01-02" {
		t.Fatalf("当日上限及总用量 %+v", got)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM steward_conversations WHERE kind='curation'`)
	f.clock.now.Add(int64(24 * time.Hour))
	tomorrow := f.next(t, false)
	if f.item(t, second.ID).Status != "in_progress" {
		t.Fatal("次日未领取第二项")
	}
	if usage := f.progress(t).Today; usage.Date != "2026-01-03" || usage.InputTokens != 0 || usage.OutputTokens != 0 {
		t.Fatalf("次日用量 %+v", usage)
	}
	f.update(t, "PUT", curationBase+"/settings", map[string]any{"daily_token_limit": nil})
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), f.clock.options().Now(), limit, 0, 0, 0))
	tomorrow.complete(t)
	schedulerWait(t, "空答安排下一次尝试", func() bool { return f.item(t, second.ID).NextAttemptAt != nil })
	f.clock.now.Store(f.item(t, second.ID).NextAttemptAt.UnixNano())
	again := f.next(t, false)
	if p := f.progress(t); p.DailyTokenLimit != nil || p.Today.InputTokens <= limit || p.State != "running" {
		t.Fatalf("不限额度时 %+v", p)
	}
	f.pause(t)
	again.complete(t)
}

func TestPostgreSQLCurationModelUnconfiguredEnabler(t *testing.T) {
	clock := newProgramClock()
	f := newSchedulerFixture(t, WithCurationProgram(true, clock.options()))
	clock.wait(t)
	mustExec(t, f.application, `UPDATE tracks SET source_status='missing'`)
	release, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: "合成正式专辑", artist: "合成正式艺人", tracks: []string{"present", "present"}})
	track := programString(t, f.application, `SELECT t.id FROM tracks t JOIN media m ON t.medium_id=m.id WHERE m.release_id=$1 AND t.position=1`, release)
	programTag(t, f.application, track, "mb_release", f.remote.ID)
	mustExec(t, f.application, `UPDATE tracks SET duration_seconds=CASE position WHEN 1 THEN 12 ELSE 16 END
		WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release)
	refreshFixtureLayers(t, f.application, release)
	f.enable(t)
	clock.advance(t, time.Minute)
	// 本地辅助和名字核对等待模型配置，程序仍写入自己识别出的对应。
	local := curationRulePending(t, f, "未配置的本地辅助")
	mustExec(t, f.application, `UPDATE curation_pending_items SET kind='local_cleanup',evidence='{"directory_key":"合成目录"}' WHERE id=$1`, local.ID)
	verification := curationRuleVerification(t, f, "未配置的名字核对")
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_pending_items WHERE id IN ($1,$2) AND status='waiting_model' AND conversation_id IS NULL`, local.ID, verification.ID)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_pending_items WHERE kind IN ('release_match','recording_match')`)
	requireCurationRuleRequestCount(t, f, 0)
	p := f.progress(t)
	if p.State != "unavailable" || p.UnavailableReason == nil || *p.UnavailableReason != "not_configured" {
		t.Fatalf("未配置开启者的进度 %+v", p)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM external_links WHERE object_type='release' AND object_id=$1 AND external_id=$2`, release, f.remote.ID)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM steward_conversations WHERE kind='curation'`)
}

func TestPostgreSQLCurationModelRestartRecovery(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	conversation := modelConversation(t, f)
	item := modelClaim(t, f, conversation, modelPending(t, f, f.a, "release_match", "恢复夹具"))
	mustExec(t, f.application, `UPDATE curation_pending_items SET attempts=1,empty_count=1,single_request=true,review_retries=2,next_attempt_at=now()+interval '30 minutes' WHERE id=$1`, item.ID)
	plan, err := runtime.NewStore(f.application.database).CreatePlan(t.Context(), f.admin.id, conversation, nil, true)
	requireCurationOK(t, err)
	batch := f.batch(t, "model")
	f.application.shutdown()
	requireCurationOK(t, f.application.app.WaitForCurationProgram(t.Context()))
	ctx, stop := context.WithCancel(t.Context())
	cfg := config.Server{DataDirectory: f.application.dataDirectory}
	app := New(ctx, cfg, f.application.database, testFrontend(), slog.New(slog.NewTextHandler(io.Discard, nil)), func(o *options) { o.pauseCatalogMaintenance = true; o.disableProgram = true }, WithCurationModel(true, model.Options{Now: newProgramClock().options().Now, PollInterval: 20 * time.Millisecond}))
	t.Cleanup(func() {
		stop()
		wait, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, join := range []func(context.Context) error{app.WaitForScanScheduler, app.WaitForScans, app.WaitForCurationProgram, app.WaitForCatalogMaintenance, app.WaitForZones, app.ShutdownSteward} {
			requireCurationOK(t, join(wait))
		}
	})
	schedulerWait(t, "启动后回收上次领取的项", func() bool {
		got, err := f.writer.PendingItem(t.Context(), item.ID)
		requireCurationOK(t, err)
		return got.Status == "waiting_model"
	})
	got, err := f.writer.PendingItem(t.Context(), item.ID)
	requireCurationOK(t, err)
	if got.Attempts != 1 || got.EmptyCount != 1 || !got.SingleRequest || got.ClaimedAt != nil || got.ConversationID != "" || got.NextAttemptAt != nil || got.ReviewRetries != 0 {
		t.Fatalf("恢复后待定项 %+v", got)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM steward_plans WHERE id=$1 AND status='superseded'`, plan.ID)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_batches WHERE id=$1 AND closed_at IS NOT NULL`, batch)
}

func TestPostgreSQL整理自查的摘要计入当天总额度(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	item := f.verification(t, f.a)
	f.update(t, "PUT", curationBase+"/settings", map[string]any{"enabled": true, "daily_token_limit": 120008})
	q := f.next(t, false)
	q.inputTokens = 120001
	q.keepName(t, item.ID, "无需工具查询")
	modelWaitResolution(t, f, item.ID, "kept")
	p := f.progress(t)
	if p.State != "limit_reached" || p.Today.InputTokens != 120001 || p.Today.OutputTokens != 7 {
		t.Fatalf("单次识别的实耗 %+v", p)
	}
	requireCurationRuleRequestCount(t, f, 1)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM steward_reviews`)
}

func TestPostgreSQLCurationModelConcurrentDailyLimits(t *testing.T) {

	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	configureModelWeb(t, f)
	first := f.verification(t, f.a)

	f.update(t, "PUT", curationBase+"/settings", map[string]any{"enabled": true, "model_concurrency": 2, "daily_token_limit": 30000})

	a := f.next(t, false)
	second := f.verification(t, f.b)
	b := f.next(t, false)
	if strings.Contains(string(a.Messages[len(a.Messages)-1].Content), second.ID) {
		a, b = b, a
	}
	if !strings.Contains(string(a.Messages[len(a.Messages)-1].Content), first.ID) ||
		!strings.Contains(string(b.Messages[len(b.Messages)-1].Content), second.ID) {
		t.Fatal("模型首条消息与两项领取不符")
	}
	if p := f.progress(t); p.Running != 2 || p.Today.InputTokens != 0 || p.Today.OutputTokens != 0 {
		t.Fatalf("两项开始时的进度 %+v", p)
	}

	thirdRelease, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{
		title: "第三张专辑", artist: "第三位艺人", tracks: []string{"present"},
	})
	third := f.verification(t, thirdRelease)

	// 模拟首项恰好用完当日 30000 token，在途的第二项仍可记账。
	a.inputTokens = 29993
	a.keepName(t, first.ID, "未找到发行依据")
	modelWaitResolution(t, f, first.ID, "kept")
	schedulerWait(t, "第一项达到日额后仍有一项运行", func() bool {
		p := f.progress(t)
		return p.Running == 1 && p.Today.InputTokens == 29993 && p.Today.OutputTokens == 7
	})
	if p := f.item(t, third.ID); p.Status != "waiting_model" || p.ConversationID != "" {
		t.Fatalf("达到上限后提前领取第三项 %+v", p)
	}

	b.inputTokens = 33
	b.keepName(t, second.ID, "已在途的发行完成核对")
	modelWaitResolution(t, f, second.ID, "kept")
	schedulerWait(t, "在途项完成且腾出全部并发名额", func() bool { return f.progress(t).Running == 0 })
	p := f.progress(t)
	if p.Today.InputTokens != 30026 || p.Today.OutputTokens != 14 || p.State != "limit_reached" {
		t.Fatalf("应只超出第二项的 40 个 token，进度 %+v", p)
	}
	if pending := f.item(t, third.ID); pending.Status != "waiting_model" || pending.Attempts != 0 || pending.ConversationID != "" {
		t.Fatalf("第三项应保留原状 %+v", pending)
	}
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM steward_conversations WHERE kind='curation'`)
}

func TestPostgreSQLCurationModelRulesSharedDailyBudget(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	chat := f.startChat(t)
	f.next(t, false).complete(t)
	finishSchedulerChat(t, chat)
	now := f.clock.options().Now()
	if usage, err := f.writer.TodayUsage(t.Context(), now); err != nil || usage.InputTokens != 0 || usage.OutputTokens != 0 {
		t.Fatalf("普通管家对话不进入共享额度：%+v %v", usage, err)
	}

	// 独立艺人队列按合同直接写共享账，不需要整理会话或待定项。
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), now, 100, 25, 0, 0))
	a, b := f.verification(t, f.a), f.verification(t, f.b)
	f.update(t, "PUT", curationBase+"/settings", map[string]any{
		"enabled": true, "daily_token_limit": 125, "model_concurrency": 1,
	})
	nextDay := curation.NextBudgetDay(now)
	p := requireCurationRulePause(t, f, "daily_limit", &nextDay)
	if p.CanRetry || p.Today.InputTokens != 100 || p.Today.OutputTokens != 25 || p.Items.WaitingModel != 2 {
		t.Fatalf("本地日限应读到艺人用量，保留原项且不允许探测：%+v", p)
	}
	f.update(t, "POST", curationBase+"/model/retry", nil)
	requireCurationRuleRequestCount(t, f, 1)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM steward_conversations WHERE kind='curation'`)

	const limit = 30000
	f.update(t, "PUT", curationBase+"/settings", map[string]int{"daily_token_limit": limit})
	first := f.next(t, false)
	requireCurationRuleItems(t, first, a.ID, b.ID)
	if want := limit - 125 - modelWireInput(first.wire); int64(first.outputLimit()) != want || want <= 0 {
		t.Fatalf("请求输出上限 %d，期望日余量减输入 = %d", first.outputLimit(), want)
	}
	first.inputTokens = limit + 13
	first.keepName(t, a.ID, "合成证据不足")
	modelWaitResolution(t, f, a.ID, "kept")
	p = requireCurationRulePause(t, f, "daily_limit", &nextDay)
	if p.Today.InputTokens != limit+113 || p.Today.OutputTokens != 32 {
		t.Fatalf("已在途的实耗应完整写进同一天：%+v", p)
	}
	schedulerWait(t, "第二项留队并等待重试", func() bool { return f.item(t, b.ID).Status == "waiting_model" })
	f.clock.now.Store(nextDay.Add(-time.Second).UnixNano())
	requireCurationRulePause(t, f, "daily_limit", &nextDay)
	requireCurationRuleRequestCount(t, f, 2)
	f.clock.now.Store(nextDay.UnixNano())
	resumed := f.next(t, false)
	requireCurationRuleItems(t, resumed, b.ID)
	resumed.keepName(t, b.ID, "合成候选结构不同")
	modelWaitResolution(t, f, b.ID, "kept")
	p = f.progress(t)
	if p.Today.Date != nextDay.Format(time.DateOnly) || p.Today.InputTokens != 13 || p.Today.OutputTokens != 7 {
		t.Fatalf("次日日界应使用新日账：%+v", p)
	}
}

func TestPostgreSQLCurationModelDailyAllowanceCannotFitInput(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	f.update(t, "PUT", stewardBase+"/settings", map[string]string{"reasoning_effort": "high"})
	item := f.verification(t, f.a)
	const limit = 30000
	now := f.clock.options().Now()
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), now, limit-5, 0, 0, 0))
	f.update(t, "PUT", curationBase+"/settings", map[string]any{"enabled": true, "model_concurrency": 1, "daily_token_limit": limit})
	nextDay := curation.NextBudgetDay(now)
	schedulerWait(t, "输入放不下时保留项至次日", func() bool {
		got := f.item(t, item.ID)
		return got.Status == "waiting_model" && got.NextAttemptAt != nil && got.NextAttemptAt.Equal(nextDay)
	})
	requireCurationRuleRequestCount(t, f, 0)
	if got := f.item(t, item.ID); got.Attempts != 0 || got.ConversationID != "" {
		t.Fatalf("未发送的待定项状态=%+v", got)
	}
	f.clock.now.Store(nextDay.Add(-time.Second).UnixNano())
	requireCurationRuleRequestCount(t, f, 0)
	f.clock.now.Store(nextDay.UnixNano())
	request := f.next(t, false)
	requireCurationRuleItems(t, request, item.ID)
	if request.ReasoningEffort != "high" {
		t.Fatalf("后台模型收到强度 %q，期望开启者的 high", request.ReasoningEffort)
	}
	if want := limit - modelWireInput(request.wire); int64(request.outputLimit()) != want || want <= 0 {
		t.Fatalf("次日请求输出上限 %d，期望新日余量减输入 = %d", request.outputLimit(), want)
	}
	request.keepName(t, item.ID, "次日合成证据不足")
	modelWaitResolution(t, f, item.ID, "kept")
}
