package app

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

// correctionRejection 是国内服务商内容风控一类的普通 HTTP 400。
var correctionRejection = schedulerHTTPFailure{status: http.StatusBadRequest, code: "content_filter", message: "合成内容风控拒绝"}

func enableSerialCorrections(t *testing.T, f *schedulerFixture) {
	t.Helper()
	f.enableWithSettings(t, map[string]any{"judgement_enabled": false, "model_concurrency": 1})
}

func correctionDigests(items []fillModelInput) []string {
	digests := make([]string, len(items))
	for i, item := range items {
		digests[i] = item.Digest
	}
	return digests
}

// 整批被普通 400 拒绝时拆成单项重发：被拒的范围单独搁置，其余照常完成，模型不暂停。
func TestPostgreSQLCorrectionSchedulerIsolatesRejectedScope(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 3)
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	enableSerialCorrections(t, f)
	first := f.nextModel(t, "mock-model", false)
	items := correctionRequestItems(t, first, 3)
	first.fail <- correctionRejection
	for i, item := range items {
		req := f.nextModel(t, "mock-model", false)
		if got := correctionRequestItems(t, req, 1); got[0].Digest != item.Digest {
			t.Fatalf("第 %d 个单项重发的范围 %s，期望 %s", i+1, got[0].Digest, item.Digest)
		}
		if i == 0 {
			req.fail <- correctionRejection
		} else {
			correctionMockReply(t, mock, req)
		}
	}
	schedulerWait(t, "其余两个范围完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 2
	})
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE status='shelved' AND last_error='request_rejected' AND attempts=1 AND run_id IS NULL AND next_attempt_at IS NULL
		AND source_digest=$1`, items[0].Digest)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_state WHERE pause_kind IS NOT NULL`)
	if p := f.progress(t); p.PauseKind != nil || p.State == "unavailable" {
		t.Fatalf("单项被拒后模型应仍可用：%+v", p)
	}
	ready, err := f.writer.ReadyCorrections(t.Context(), f.clock.options().Now().Add(time.Hour), nil)
	requireCurationOK(t, err)
	if len(ready) != 0 {
		t.Errorf("被拒范围搁置后仍可领取：%+v", ready)
	}
	requireCurationRuleRequestCount(t, f, 4)
}

// 连续十个不同范围同样被拒才暂停为 configuration；手动重试后只领取没试过的范围，不再回到同一批。
func TestPostgreSQLCorrectionSchedulerRejectionStreakPausesOnce(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 11)
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	enableSerialCorrections(t, f)
	var rejected []string
	for _, size := range []int{8, 3} {
		batch := f.nextModel(t, "mock-model", false)
		items := correctionRequestItems(t, batch, size)
		batch.fail <- correctionRejection
		for _, item := range items {
			if len(rejected) == curation.FailureStreakLimit {
				break
			}
			req := f.nextModel(t, "mock-model", false)
			if got := correctionRequestItems(t, req, 1); got[0].Digest != item.Digest {
				t.Fatalf("单项重发的范围 %s，期望 %s", got[0].Digest, item.Digest)
			}
			req.fail <- correctionRejection
			rejected = append(rejected, item.Digest)
		}
	}
	p := requireCurationRulePause(t, f, "configuration", nil)
	if p.ReasonDetail == nil || !strings.Contains(*p.ReasonDetail, "模型连续拒绝了十项相同类型的请求") || !strings.Contains(*p.ReasonDetail, correctionRejection.message) {
		t.Fatalf("暂停原因 %v", p.ReasonDetail)
	}
	b3RequireCount(t, f.application, 10, `SELECT count(*) FROM curation_correction_scopes WHERE status='shelved' AND last_error='request_rejected' AND attempts=1`)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND attempts=0 AND run_id IS NULL`)
	requireCurationRuleRequestCount(t, f, 12)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- f.application.request(t, "POST", curationBase+"/model/retry", nil, &f.admin, nil) }()
	f.nextModel(t, "mock-model", false).tool(t, "roomusic_probe", map[string]string{})
	select {
	case response := <-done:
		if response.Code != http.StatusOK {
			t.Fatalf("手动测试 HTTP %d：%s", response.Code, response.Body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("手动测试请求未返回")
	}
	resumed := f.nextModel(t, "mock-model", false)
	items := correctionRequestItems(t, resumed, 1)
	if slices.Contains(rejected, items[0].Digest) {
		t.Fatalf("手动重试后又领取了已被拒的范围 %s", items[0].Digest)
	}
	correctionMockReply(t, mock, resumed)
	schedulerWait(t, "未试过的范围完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 1
	})
	select {
	case req := <-f.requests:
		t.Fatalf("所有范围处理完后仍发出请求 %s", req.wire)
	case <-time.After(300 * time.Millisecond):
	}
	if p := f.progress(t); p.PauseKind != nil {
		t.Fatalf("手动重试成功后仍暂停：%+v", p)
	}
}

// 一次 429 先在请求内按 Retry-After 短重试，成功后修正完成，模型段不进入全局暂停。
func TestPostgreSQLCorrectionSchedulerRetriesRateLimitInRequest(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	enableSerialCorrections(t, f)
	first := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, first, 1)
	first.fail <- schedulerHTTPFailure{status: http.StatusTooManyRequests, retryAfter: "1"}
	retry := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, retry, 1)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_state WHERE pause_kind IS NOT NULL`)
	correctionMockReply(t, mock, retry)
	schedulerWait(t, "重试后修正完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND attempts=1`) == 1
	})
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_state WHERE pause_kind IS NOT NULL OR reason_code IS NOT NULL`)
	requireCurationRuleRequestCount(t, f, 2)
}

// 日余量压低了回复上限、回复写满后截断：按额度不足延到次日，不记 output_limit 搁置。
func TestPostgreSQLCorrectionSchedulerDefersQuotaTruncation(t *testing.T) {
	logger, logs := jsonLogger()
	f := newSchedulerFixtureWithLogger(t, logger, nil, nil)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	const limit, remaining = 1_000_000, 20_000
	now := f.clock.options().Now()
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), now, limit-remaining, 0, 0, 0))
	f.enableWithSettings(t, map[string]any{"judgement_enabled": false, "model_concurrency": 1, "daily_token_limit": limit})
	req := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, req, 1)
	input := modelWireInput(req.wire)
	output := req.outputLimit()
	if want := remaining - input; int64(output) != want || want <= 0 {
		t.Fatalf("请求输出上限 %d，期望日余量减输入 %d", output, want)
	}
	req.reply <- "data: " + `{"choices":[{"index":0,"delta":{"content":"{\"items\":{"},"finish_reason":"length"}]}` + "\n\n" +
		"data: " + fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":%d,"completion_tokens":%d}}`, input, output) + "\n\n" +
		"data: [DONE]\n\n"
	nextDay := curation.NextBudgetDay(now)
	schedulerWait(t, "截断的范围延到次日", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND run_id IS NULL AND next_attempt_at=$1`, nextDay) == 1
	})
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE attempts=0 AND last_error IS NULL`)
	usage := logEvents(t, logs, "curation.correction.usage")
	if len(usage) != 1 || usage[0]["code"] != "daily_limit" {
		t.Fatalf("应记录一次 daily_limit 修正用量事件，实际 %+v", usage)
	}
	if p := f.progress(t); p.State != "limit_reached" {
		t.Fatalf("写满日余量后应停在日限：%+v", p)
	}
}

// 调高或取消日上限时，延到下一个额度日零点的待定项和修正范围立即可以领取；其他延期和降低额度不受影响。
func TestPostgreSQLCurationSettingsRaiseReleasesBudgetDeferrals(t *testing.T) {
	f := newSchedulerFixture(t)
	releases := schedulerCorrectionScopes(t, f, 2)
	keys := make([]string, len(releases))
	for i, release := range releases {
		keys[i] = programString(t, f.application, `SELECT directory_key FROM curation_correction_scopes WHERE $1::uuid=ANY(release_ids)`, release)
	}
	item := f.verification(t, f.a)
	for _, tc := range []struct {
		name    string
		limit   any
		release bool
	}{
		{"降低日上限", 20000, false},
		{"保持日上限", 30000, false},
		{"调高日上限", 40000, true},
		{"取消日上限", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.update(t, http.MethodPut, curationBase+"/settings", map[string]int{"daily_token_limit": 30000})
			// 设置接口按服务器时钟计算下一个额度日。
			budgetDay := curation.NextBudgetDay(time.Now())
			sourceRetry := time.Now().Add(10 * time.Minute).UTC().Truncate(time.Second)
			mustExec(t, f.application, `UPDATE curation_correction_scopes SET next_attempt_at=$2 WHERE directory_key=$1`, keys[0], budgetDay)
			mustExec(t, f.application, `UPDATE curation_correction_scopes SET next_attempt_at=$2 WHERE directory_key=$1`, keys[1], sourceRetry)
			mustExec(t, f.application, `UPDATE curation_pending_items SET next_attempt_at=$2 WHERE id=$1`, item.ID, budgetDay)

			f.update(t, http.MethodPut, curationBase+"/settings", map[string]any{"daily_token_limit": tc.limit})
			released := 0
			if tc.release {
				released = 1
			}
			b3RequireCount(t, f.application, released, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND next_attempt_at IS NULL`, keys[0])
			b3RequireCount(t, f.application, released, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_model' AND next_attempt_at IS NULL`, item.ID)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1 AND next_attempt_at=$2`, keys[1], sourceRetry)
			ready, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
			requireCurationOK(t, err)
			if got := len(ready); got != released || got == 1 && ready[0].Key != keys[0] {
				t.Errorf("可领取范围 %+v，期望 %d 个", ready, released)
			}
		})
	}
}

// 两个会话并发时按并发槽位预留日余量：同时在途的输入加回复上限之和不超过日余量，第二项不被挡在第一项之后。
func TestPostgreSQLCurationModelConcurrentDailyReservation(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	first := f.verification(t, f.a)
	const limit = 200_000
	f.enableWithSettings(t, map[string]any{"model_concurrency": 2, "daily_token_limit": limit})
	a := f.next(t, false)
	requireCurationRuleItems(t, a, first.ID)
	second := f.verification(t, f.b)
	b := f.next(t, false)
	requireCurationRuleItems(t, b, second.ID)
	held := modelWireInput(a.wire) + int64(a.outputLimit()) + modelWireInput(b.wire) + int64(b.outputLimit())
	if a.outputLimit() <= 0 || b.outputLimit() <= 0 || held > limit {
		t.Fatalf("在途请求预留 %d（回复上限 %d、%d），超出日上限 %d", held, a.outputLimit(), b.outputLimit(), limit)
	}
	a.keepName(t, first.ID, "合成证据不足")
	b.keepName(t, second.ID, "合成证据不足")
	modelWaitResolution(t, f, first.ID, "kept")
	modelWaitResolution(t, f, second.ID, "kept")
}

// 额度延期释放只在同一次领取确有来源失败时计一次来源重试，与按来源恢复释放相同；没有来源失败时不计。
func TestPostgreSQLBudgetReleaseSourceRetryCount(t *testing.T) {
	f := newCurationFixture(t)
	next := curation.NextBudgetDay(time.Now())
	for _, tc := range []struct {
		name    string
		failure bool
		want    int
	}{
		{"没有来源失败", false, 0},
		{"同次领取有来源失败", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conversation := modelConversation(t, f)
			item := modelClaim(t, f, conversation, modelPending(t, f, f.a, "release_match", "额度延期夹具"+tc.name))
			if tc.failure {
				requireCurationOK(t, f.writer.RecordClaimSourceFailure(t.Context(), item, conversation, time.Now().Add(time.Minute)))
			}
			requireCurationOK(t, f.writer.ReleaseClaimed(t.Context(), conversation, false, &next))
			got, err := f.writer.PendingItem(t.Context(), item.ID)
			requireCurationOK(t, err)
			if got.SourceRetryCount != tc.want || got.ClaimSourceRecoveryAt != nil || got.NextAttemptAt == nil || !got.NextAttemptAt.Equal(next) || got.Attempts != 0 {
				t.Fatalf("额度延期后 source_retry_count=%d（期望 %d），恢复时刻=%v，下次=%v，计次=%d",
					got.SourceRetryCount, tc.want, got.ClaimSourceRecoveryAt, got.NextAttemptAt, got.Attempts)
			}
			mustExec(t, f.application, `UPDATE curation_pending_items SET status='resolved',resolution='kept',resolved_at=now() WHERE id=$1`, item.ID)
		})
	}
}
