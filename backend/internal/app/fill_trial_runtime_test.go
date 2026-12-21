package app

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	stewardapi "github.com/qlqq/roomusic/backend/internal/steward/httpapi"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func fillRuntimeRequest(t *testing.T) (stewardapi.FillTrialRequest, int64) {
	t.Helper()
	request := stewardapi.FillTrialRequest{
		System: "合成提示", Budget: 30_000,
		Messages: []provider.Message{fillTextMessage(provider.RoleUser, "合成输入")},
	}
	size, err := provider.RequestTokens(provider.ProtocolOpenAI, "http://127.0.0.1", provider.Request{
		Model: "synthetic-model", System: request.System, Messages: request.Messages,
	})
	if err != nil {
		t.Fatal(err)
	}
	return request, size
}

// fillTruncatedFrames 是 OpenAI 协议下因输出上限截断的回复，回复用量为 output。
func fillTruncatedFrames(output int) string {
	return "data: " + `{"choices":[{"index":0,"delta":{"content":"{\"items\":{"},"finish_reason":"length"}]}` + "\n\n" +
		"data: " + fmt.Sprintf(`{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":%d}}`, output) + "\n\n" +
		"data: [DONE]\n\n"
}

// 修正与只读试填遇到临时错误先按 BackgroundRetry 短重试，重试成功不交回调度器；普通拒绝不重试。
func TestFillTrialMessagesRetriesTemporaryFailures(t *testing.T) {
	success := fillCacheFrames(t, provider.ProtocolOpenAI, false, "合成报告", `{"prompt_tokens":20,"completion_tokens":5}`)
	for _, tc := range []struct {
		name     string
		failure  fillUpstreamResponse
		requests int
		wait     time.Duration
	}{
		{"429 遵守 Retry-After", fillUpstreamResponse{status: http.StatusTooManyRequests, retryAfter: "1", body: `{"error":{"message":"合成限流"}}`}, 2, time.Second},
		{"503 按退避重试", fillUpstreamResponse{status: http.StatusServiceUnavailable, body: `{"error":{"message":"合成服务暂不可用"}}`}, 2, 0},
		{"流内错误帧按临时错误重试", fillUpstreamResponse{body: "event: error\ndata: " + `{"error":{"message":"合成上游中断","code":"upstream_error"}}` + "\n\n"}, 2, 0},
		{"普通 400 不重试", fillUpstreamResponse{status: http.StatusBadRequest, body: `{"error":{"code":"content_filter","message":"合成风控拒绝"}}`}, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, _ := fillRuntimeRequest(t)
			api, captured := newFillScriptEndpoint(t, provider.ProtocolOpenAI, false, tc.failure, fillUpstreamResponse{body: success})
			started := time.Now()
			reply, err := api.FillTrialMessages(t.Context(), fillCacheActor, "", request)
			elapsed := time.Since(started)
			if got := len(captured()); got != tc.requests {
				t.Fatalf("上游收到 %d 个请求，期望 %d；错误 %v", got, tc.requests, err)
			}
			if tc.requests == 1 {
				var failure *provider.Error
				if !errors.As(err, &failure) || failure.BackgroundClass() != "request_rejected" {
					t.Fatalf("普通拒绝应原样交回 request_rejected，实际 %v", err)
				}
				return
			}
			if err != nil || reply.Answer != "合成报告" {
				t.Fatalf("重试后应得到答复，实际 %+v，错误 %v", reply, err)
			}
			if elapsed < tc.wait {
				t.Errorf("重试等待 %v，未遵守 Retry-After %v", elapsed, tc.wait)
			}
			if reply.Usage.InputTokens == nil || *reply.Usage.InputTokens != 20 || reply.Usage.OutputTokens == nil || *reply.Usage.OutputTokens != 5 {
				t.Errorf("用量应合计各次尝试，实际 %+v", reply.Usage)
			}
		})
	}
}

// 修正批次遇到一次 429 时在请求内重试，成功后正常完成，不交给调度器进入全局暂停。
func TestCorrectionTextRetriesRateLimit(t *testing.T) {
	item := curation.FillItem{ID: "合成范围", Digest: "合成摘要", Releases: []curation.FillRelease{{
		ID: "合成发行", Files: []curation.FillFile{{ID: "合成文件", Tags: map[string][]string{"COMMENT": {"首版"}}}},
	}}}
	m := newFillRow(item, 1).modelInput
	answer := fillTestReply(t, m, curation.FillField{Target: "r1", Field: "edition", Value: "首版", Source: curation.FillCitation{File: "f1", Tag: "COMMENT", Quote: "首版"}})
	api, captured := newFillScriptEndpoint(t, provider.ProtocolOpenAI, false,
		fillUpstreamResponse{status: http.StatusTooManyRequests, retryAfter: "0", body: `{"error":{"message":"合成限流"}}`},
		fillUpstreamResponse{body: fillCacheFrames(t, provider.ProtocolOpenAI, false, string(answer), `{"prompt_tokens":30,"completion_tokens":6}`)},
	)
	reply, err := (backgroundLauncher{api: api}).CorrectionText(t.Context(), fillCacheActor, "", 30_000, 0, nil, []curation.FillItem{item})
	if err != nil || reply.Failure != nil || reply.Code != "" {
		t.Fatalf("429 后应重试成功，实际 %+v，错误 %v", reply, err)
	}
	if got := len(captured()); got != 2 || reply.Calls != 1 || reply.Input != 30 || reply.Output != 6 {
		t.Fatalf("上游收到 %d 个请求，修正用量 %+v", got, reply)
	}
	if len(reply.Rows) != 1 || len(reply.Rows[0].Checks) != 1 || !reply.Rows[0].Checks[0].Accepted {
		t.Fatalf("重试后的答复应通过核对：%+v", reply.Rows)
	}
}

// 截断按上限来源分类：日余量压低的上限写满算额度不足，配置的上限或模型自身截断算 output_limit。
func TestFillTrialMessagesTruncationBySource(t *testing.T) {
	for _, tc := range []struct {
		name      string
		maxOutput int64
		// remaining 是日余量减本次输入后的回复上限；负数表示不计日额度。
		remaining int64
		output    int
		daily     bool
	}{
		{"日余量压低的上限写满", 0, 512, 512, true},
		{"日余量小于配置上限并写满", 4096, 512, 512, true},
		{"配置上限更小", 256, 5000, 256, false},
		{"不计日额度", 0, -1, 300, false},
		{"日余量充足时模型自身截断", 0, 100_000, 300, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, size := fillRuntimeRequest(t)
			request.MaxOutput = tc.maxOutput
			if tc.remaining >= 0 {
				request.DailyOutput = fixedDay(size + tc.remaining)
			}
			api, captured := newFillCacheEndpoint(t, provider.ProtocolOpenAI, false, fillTruncatedFrames(tc.output))
			_, err := api.FillTrialMessages(t.Context(), fillCacheActor, "", request)
			if len(captured()) != 1 {
				t.Fatalf("期望一次模型请求，实际 %d 次", len(captured()))
			}
			var unavailable *stewardapi.ModelUnavailable
			daily := errors.As(err, &unavailable) && unavailable.Reason == "daily_limit"
			if tc.daily && !daily {
				t.Fatalf("额度压低的截断应为 daily_limit，实际 %v", err)
			}
			if !tc.daily && !errors.Is(err, stewardapi.ErrFillOutputLimit) {
				t.Fatalf("应为输出上限截断，实际 %v", err)
			}
		})
	}
}

// 修正批次里额度压低的截断交回 daily_limit，由调度器延到次日而不是搁置。
func TestCorrectionTextQuotaCappedTruncationIsDailyLimit(t *testing.T) {
	item, _, _ := fillCacheRepairFixture(t)
	api, _ := newFillCacheEndpoint(t, provider.ProtocolOpenAI, false, fillTruncatedFrames(64))
	day := func(n int64) int64 { return 64 }
	reply, err := (backgroundLauncher{api: api}).CorrectionText(t.Context(), fillCacheActor, "", 30_000, 0, day, []curation.FillItem{item})
	if err != nil || reply.Code != "daily_limit" || reply.Failure != nil || reply.Calls != 1 {
		t.Fatalf("额度压低的截断应记 daily_limit，实际 %+v，错误 %v", reply, err)
	}
}
