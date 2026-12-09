package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

func projectCorrections(t *testing.T, app *integrationTestApplication, releases ...string) {
	t.Helper()
	tx, err := app.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, curation.ProjectCorrectionScopes(t.Context(), tx, releases, nil))
	requireCurationOK(t, tx.Commit())
}

func seedCorrectionRelease(t *testing.T, app *integrationTestApplication, root, directory, title string) (string, string) {
	t.Helper()
	release, _ := insertGroupedRelease(t, app, root, groupedRelease{title: title, artist: "合成艺人", tracks: []string{"present"}})
	mustExec(t, app, `UPDATE releases SET relative_directory=$2 WHERE id=$1`, release, directory)
	mustExec(t, app, `UPDATE tracks SET relative_path=$2 FROM media WHERE tracks.medium_id=media.id AND media.release_id=$1`, release, directory+"/"+title+".flac")
	track := programString(t, app, `SELECT t.id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1`, release)
	return release, track
}

func schedulerCorrectionScopes(t *testing.T, f *schedulerFixture, n int) []string {
	t.Helper()
	var releases []string
	for i := range n {
		release, _ := seedCorrectionRelease(t, f.application, f.rootID, fmt.Sprintf("合成目录 %d", i+1), fmt.Sprintf("扫描专辑 %d", i+1))
		releases = append(releases, release)
	}
	projectCorrections(t, f.application, releases...)
	b3RequireCount(t, f.application, n, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting'`)
	return releases
}

func correctionRequestItems(t *testing.T, req schedulerRequest, want int) []fillModelInput {
	t.Helper()
	if len(req.Tools) != 0 || len(req.Messages) < 2 || !strings.Contains(string(req.Messages[0].Content), "你在整理本地音乐目录") {
		t.Fatalf("期望零工具修正请求，得到 %s", req.wire)
	}
	var text string
	requireCurationOK(t, json.Unmarshal(req.Messages[len(req.Messages)-1].Content, &text))
	var items []fillModelInput
	requireCurationOK(t, json.Unmarshal([]byte(text), &items))
	if len(items) != want {
		t.Fatalf("修正批量 %d，期望 %d", len(items), want)
	}
	return items
}

func correctionMockReply(t *testing.T, mock *upstreammock.Server, req schedulerRequest) {
	t.Helper()
	response := httptest.NewRecorder()
	mock.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/openai/chat/v1/chat/completions", strings.NewReader(string(req.wire))))
	if response.Code != http.StatusOK {
		t.Fatalf("upstreammock HTTP %d，响应 %s", response.Code, response.Body)
	}
	req.reply <- response.Body.String()
}

func correctionSchedulerModel(t *testing.T, f *schedulerFixture, name string) {
	t.Helper()
	f.update(t, http.MethodPut, stewardBase+"/settings", map[string]string{"endpoint": f.endpoint, "protocol": "openai", "model": name})
}

func TestPostgreSQLCorrectionSchedulerBatchPriorityAndUsage(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 9)
	verify := queueModelVerification(t, f, "verify_name", curation.VerificationCandidate{
		ReleaseID: f.a, Field: "title", Before: "合成曲名", After: "合成曲目", Structure: true,
	})
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]any{"enabled": true, "model_concurrency": 1})
	request := f.nextModel(t, "mock-model", false)
	requireCurationRuleItems(t, request, verify)
	request.keepName(t, verify, "本地出处无法确认")
	first := f.nextModel(t, "mock-model", false)
	items := correctionRequestItems(t, first, 8)
	conversations := countRows(t, f.application, `SELECT count(*) FROM steward_conversations`)
	usage := f.progress(t).Today
	correctionMockReply(t, mock, first)
	// 一个槽位依次提交八个目录的修正，逐项等到落库再等待下批请求。
	for done := 1; done <= len(items); done++ {
		schedulerWait(t, fmt.Sprintf("首批至少完成 %d 个修正范围", done), func() bool {
			return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) >= done
		})
	}
	last := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, last, 1)
	f.pause(t)
	correctionMockReply(t, mock, last)
	schedulerWait(t, "两批修正完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 9
	})
	b3RequireCount(t, f.application, conversations, `SELECT count(*) FROM steward_conversations`)
	b3RequireCount(t, f.application, 9, `SELECT count(*) FROM curation_correction_values WHERE field='album' AND value=sources->0->>'quote'`)
	requireProgressUpdate(t, func() error {
		after := f.progress(t).Today
		if after.InputTokens-usage.InputTokens != 24 || after.OutputTokens-usage.OutputTokens != 16 {
			return fmt.Errorf("两次修正应累计 mock 的输入／输出用量，调用前 %+v，调用后 %+v", usage, after)
		}
		return nil
	})
}

func TestPostgreSQLCorrectionSchedulerCacheUsage(t *testing.T) {
	f := newSchedulerFixture(t)
	f.update(t, http.MethodPut, stewardBase+"/settings", map[string]string{"endpoint": f.endpoint, "protocol": string(provider.ProtocolMessages), "model": "test-main"})
	schedulerCorrectionScopes(t, f, 1)
	f.enable(t)
	request := f.next(t, false)
	blocks := decodeFillCacheWire[[]fillCacheWireBlock](t, request.Messages[len(request.Messages)-1].Content)
	if len(blocks) != 1 {
		t.Fatalf("修正请求应有一个用户文字块：%+v", blocks)
	}
	var items []fillModelInput
	requireCurationOK(t, json.Unmarshal([]byte(blocks[0].Text), &items))
	if len(items) != 1 {
		t.Fatalf("修正批次项目数为 %d，期望 1", len(items))
	}
	answer := fillTestReply(t, items[0])
	request.reply <- fillCacheFrames(t, provider.ProtocolMessages, false, string(answer),
		`{"input_tokens":25,"cache_read_input_tokens":19,"cache_creation_input_tokens":7}`)
	schedulerWait(t, "修正完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 1
	})
	want := curation.ModelUsage{Date: f.clock.options().Now().Format(time.DateOnly), InputTokens: 51, OutputTokens: 5, CachedInputTokens: 19, CacheWriteTokens: 7}
	if got := f.progress(t).Today; got != want {
		t.Fatalf("修正批次用量 = %+v，期望 %+v", got, want)
	}
}

func TestPostgreSQLCorrectionSchedulerSplitAndIsolate(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 8)
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	f.enable(t)
	initial := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, initial, 8)
	initial.reply <- initial.frame(t, map[string]string{"content": `{"items":[`}, "stop")
	left := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, left, 4)
	left.reply <- left.frame(t, map[string]string{"content": `{"items":[`}, "length")
	for range 2 {
		half := f.nextModel(t, "mock-model", false)
		correctionRequestItems(t, half, 2)
		correctionMockReply(t, mock, half)
	}
	right := f.nextModel(t, "mock-model", false)
	items := correctionRequestItems(t, right, 4)
	row := func(i int, digest string) string {
		item := items[i]
		item.Digest = digest
		return string(answerJSON(t, item.ID)) + ":" + string(answerJSON(t, fillTestRow(item)))
	}
	raw := `{"items":{` + row(0, items[0].Digest) + "," + row(0, items[0].Digest) + "," + row(2, "错误摘要") + "," + row(3, items[3].Digest) + "}}"
	right.reply <- right.frame(t, map[string]string{"content": raw}, "stop")
	schedulerWait(t, "有效行完成且三种错误独立计次", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE attempts=1 AND status IN ('done','waiting')`) == 8
	})
	b3RequireCount(t, f.application, 5, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`)
	for _, reason := range []string{"duplicate_row", "missing_row", "digest_mismatch"} {
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND last_error=$1`, reason)
	}
	f.pause(t)
	correctionSchedulerModel(t, f, "mock-reviewer")
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET next_attempt_at=NULL WHERE status='waiting'`)
	select {
	case req := <-f.requests:
		t.Fatalf("暂停期间发送修正请求 %s", req.wire)
	case <-time.After(150 * time.Millisecond):
	}
	_, err = f.writer.SetPaused(t.Context(), f.admin.id, false)
	requireCurationOK(t, err)
	for attempt := 2; attempt <= 3; attempt++ {
		retry := f.nextModel(t, "mock-reviewer", false)
		correctionRequestItems(t, retry, 3)
		retry.reply <- retry.frame(t, map[string]string{"content": `{"items":{}}`}, "stop")
		schedulerWait(t, "错误范围增加一次尝试", func() bool {
			return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE attempts=$1`, attempt) == 3
		})
		if attempt == 2 {
			f.clock.now.Add(int64(time.Minute))
		}
	}
	b3RequireCount(t, f.application, 3, `SELECT count(*) FROM curation_correction_scopes WHERE status='shelved' AND last_error='missing_row'`)
	b3RequireCount(t, f.application, 5, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND model='mock-model'`)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM steward_conversations`)
}

func TestPostgreSQLCorrectionSchedulerProviderFailuresAndBudget(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	f.enable(t)
	for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		req := f.nextModel(t, "mock-model", false)
		correctionRequestItems(t, req, 1)
		req.fail <- schedulerHTTPFailure{status: status, retryAfter: "10"}
		schedulerWait(t, "服务商退避释放范围且不增加计次", func() bool {
			return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting' AND attempts=0 AND run_id IS NULL`) == 1
		})
		f.clock.now.Add(int64(time.Minute))
	}
	req := f.nextModel(t, "mock-model", false)
	correctionMockReply(t, mock, req)
	schedulerWait(t, "服务恢复后修正完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done' AND attempts=1`) == 1
	})
	f.pause(t)
	release, track := seedCorrectionRelease(t, f.application, f.rootID, "大输入目录", "大输入专辑")
	mustExec(t, f.application, `UPDATE tracks SET relative_path=$2 WHERE id=$1`, track, "大输入目录/"+strings.Repeat("long test input ", 1400)+".flac")
	projectCorrections(t, f.application, release)
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]int{"max_request_tokens": 1500})
	_, err = f.writer.SetPaused(t.Context(), f.admin.id, false)
	requireCurationOK(t, err)
	schedulerWait(t, "超出单次请求预算的范围搁置", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='shelved' AND last_error='request_budget' AND attempts=1`) == 1
	})
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM steward_conversations`)
}

func TestPostgreSQLCorrectionSchedulerSSEFailureSetsTemporaryPause(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	f.enable(t)
	req := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, req, 1)
	const message = "Upstream service temporarily unavailable"
	req.reply <- `data: {"choices":[{"index":0,"delta":{"content":"partial"}}]}` + "\n\n" +
		"event: error\n" + fmt.Sprintf(`data: {"error":{"message":%q,"code":"upstream_error"}}`, message) + "\n\n"
	var progress curation.ModelProgress
	schedulerWait(t, "流内错误后模型段暂停", func() bool {
		progress = f.progress(t)
		return progress.PauseKind != nil && progress.Running == 0
	})
	wantRetry := f.clock.options().Now().Add(5 * time.Second)
	if *progress.PauseKind != "temporary" || progress.RetryAt == nil || !progress.RetryAt.Equal(wantRetry) {
		t.Fatalf("期望模型段暂停为 temporary，恢复时间为 %v，实际类别=%q，恢复时间=%v", wantRetry, *progress.PauseKind, progress.RetryAt)
	}
	if progress.ReasonDetail == nil || *progress.ReasonDetail != message {
		t.Fatalf("期望模型段暂停原因为 %q，实际 %v", message, progress.ReasonDetail)
	}
}

func TestPostgreSQLCorrectionSchedulerShelvesSingleOutputLimit(t *testing.T) {
	logger, logs := jsonLogger()
	f := newSchedulerFixtureWithLogger(t, logger, nil, nil)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	f.enable(t)
	req := f.nextModel(t, "mock-model", false)
	correctionRequestItems(t, req, 1)
	req.reply <- req.frame(t, map[string]string{"content": `{"items":{`}, "length")

	schedulerWait(t, "截断的单个范围处理结束", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE attempts=1 AND run_id IS NULL`) == 1
	})
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE status='shelved' AND last_error='output_limit' AND attempts=1 AND run_id IS NULL
		AND next_attempt_at IS NULL AND redo_requested_at IS NULL`)
	ready, err := f.writer.ReadyCorrections(t.Context(), f.clock.options().Now().Add(time.Hour), nil)
	requireCurationOK(t, err)
	if len(ready) != 0 {
		t.Errorf("截断后仍可领取修正范围：%+v", ready)
	}
	requireCurationRuleRequestCount(t, f, 1)
	usage := logEvents(t, logs, "curation.correction.usage")
	if len(usage) != 1 || usage[0]["code"] != "output_limit" || usage[0]["items"] != float64(1) || usage[0]["calls"] != float64(1) {
		t.Errorf("应记录一次单范围截断的用量事件，实际 %+v", usage)
	}
}
