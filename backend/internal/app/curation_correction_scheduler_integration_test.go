package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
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

// 旧版本把超大的总曲数存进了库里：读取这类专辑不能报错，其他专辑的待办也照常生成。
func TestPostgreSQLCorrectionScopesWithStoredHugeTrackTotal(t *testing.T) {
	f := newCurationFixture(t)
	huge, _ := seedCorrectionRelease(t, f.application, f.rootID, "合成目录 1", "扫描专辑 1")
	normal, _ := seedCorrectionRelease(t, f.application, f.rootID, "合成目录 2", "扫描专辑 2")
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"track_total":99999999999}' FROM media m WHERE m.id=medium_id AND m.release_id=$1`, huge)
	projectCorrections(t, f.application, huge, normal)
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_correction_scopes WHERE status='waiting'`)
	f.enable(t)
	claims, err := f.writer.ReadyCorrections(t.Context(), time.Now(), nil)
	requireCurationOK(t, err)
	items, err := f.writer.ClaimCorrections(t.Context(), uuid.New(), claims)
	requireCurationOK(t, err)
	if len(items) != 2 {
		t.Fatalf("应领取两张专辑的修正，实际 %+v", items)
	}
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

func enableCorrectionScheduler(t *testing.T, f *schedulerFixture) {
	t.Helper()
	f.enableWithSettings(t, map[string]any{"judgement_enabled": false})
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
	f.enableWithSettings(t, map[string]any{
		"model_concurrency": 1,
	})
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
	enableCorrectionScheduler(t, f)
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
	enableCorrectionScheduler(t, f)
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

func TestPostgreSQLCorrectionSchedulerSplitsUpstreamContextRejection(t *testing.T) {
	logger, logs := jsonLogger()
	f := newSchedulerFixtureWithLogger(t, logger, nil, nil)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 4)
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	rejection := schedulerHTTPFailure{
		status: http.StatusBadRequest, code: "context_length_exceeded",
		message: "This request exceeds the model's maximum context length.",
	}
	const outputLimit = 4096
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]int{"max_output_tokens": outputLimit})
	enableCorrectionScheduler(t, f)
	next := func(want int) (schedulerRequest, []fillModelInput) {
		t.Helper()
		req := f.nextModel(t, "mock-model", false)
		if got := req.outputLimit(); got != outputLimit {
			t.Errorf("请求输出上限 %d，期望 %d", got, outputLimit)
		}
		return req, correctionRequestItems(t, req, want)
	}
	first, items := next(4)
	first.fail <- rejection

	for _, step := range []struct {
		items  []fillModelInput
		reject bool
	}{
		{items[:2], true},
		{items[:1], true},
		{items[1:2], false},
		{items[2:], false},
	} {
		req, got := next(len(step.items))
		if !slices.EqualFunc(got, step.items, func(a, b fillModelInput) bool { return a.Digest == b.Digest }) {
			t.Fatalf("拆批范围 %v，期望 %v", got, step.items)
		}
		if step.reject {
			req.fail <- rejection
		} else {
			correctionMockReply(t, mock, req)
		}
	}
	schedulerWait(t, "其余三个修正范围完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 3
	})
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE status='shelved' AND last_error='request_budget' AND attempts=1 AND run_id IS NULL
		AND source_digest=$1`, items[0].Digest)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_model_state WHERE pause_kind IS NOT NULL OR reason_code IS NOT NULL`)
	if progress := f.progress(t); !progress.Configured || progress.State == "unavailable" || progress.PauseKind != nil {
		t.Errorf("超长拒收后模型应仍可用，实际 %+v", progress)
	}
	usage := logEvents(t, logs, "curation.correction.usage")
	if len(usage) != 5 {
		t.Fatalf("期望五次修正请求，实际 %+v", usage)
	}
	for _, event := range usage[:3] {
		if event["code"] != "request_budget" {
			t.Errorf("上游超长拒收应归为 request_budget，实际 %+v", event)
		}
	}
}

func TestPostgreSQLCorrectionSettingsReopenShelvedScopes(t *testing.T) {
	f := newSchedulerFixture(t)
	releases := schedulerCorrectionScopes(t, f, 3)
	pending := f.verification(t, f.a)
	reasons := []string{"request_budget", "output_limit", "missing_row"}
	keys := make([]string, len(reasons))
	for i, release := range releases {
		keys[i] = programString(t, f.application, `SELECT directory_key FROM curation_correction_scopes WHERE $1::uuid=ANY(release_ids)`, release)
	}
	for _, tc := range []struct {
		name      string
		oldOutput any
		patch     map[string]any
		reopen    string
	}{
		{"调高发送上限", 4096, map[string]any{"max_request_tokens": 288000}, "request_budget"},
		{"降低发送上限", 4096, map[string]any{"max_request_tokens": 128000}, ""},
		{"调高回复上限", 4096, map[string]any{"max_output_tokens": 8192}, "output_limit"},
		{"清除回复上限", 4096, map[string]any{"max_output_tokens": nil}, "output_limit"},
		{"保持回复上限", 4096, map[string]any{"max_output_tokens": 4096}, ""},
		{"降低回复上限", 4096, map[string]any{"max_output_tokens": 2048}, ""},
		{"从不限改为设限", nil, map[string]any{"max_output_tokens": 4096}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mustExec(t, f.application, `UPDATE curation_settings SET max_request_tokens=272000,max_output_tokens=$1 WHERE id=1`, tc.oldOutput)
			for i, reason := range reasons {
				mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='shelved',attempts=3,last_error=$2,
					next_attempt_at='2099-01-01' WHERE directory_key=$1`, keys[i], reason)
			}
			mustExec(t, f.application, `UPDATE curation_pending_items SET status='shelved',model_stop_code='content_too_long',
				shelved_reason='内容太长',shelved_reason_en='Content too long' WHERE id=$1`, pending.ID)

			f.update(t, http.MethodPut, curationBase+"/settings", tc.patch)
			ready, err := f.writer.ReadyCorrections(t.Context(), f.clock.options().Now(), nil)
			requireCurationOK(t, err)
			var wantReady []string
			for i, reason := range reasons {
				if reason == tc.reopen {
					wantReady = append(wantReady, keys[i])
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
						AND status='waiting' AND attempts=0 AND last_error IS NULL AND next_attempt_at IS NULL`, keys[i])
				} else {
					b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE directory_key=$1
						AND status='shelved' AND attempts=3 AND last_error=$2 AND next_attempt_at='2099-01-01'`, keys[i], reason)
				}
			}
			if len(wantReady) != len(ready) || len(ready) == 1 && ready[0].Key != wantReady[0] {
				t.Errorf("可领取范围 %+v，期望 %v", ready, wantReady)
			}
			if tc.reopen == "request_budget" {
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_model'
					AND model_stop_code IS NULL AND shelved_reason IS NULL AND shelved_reason_en IS NULL`, pending.ID)
			} else {
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='shelved'
					AND model_stop_code='content_too_long'`, pending.ID)
			}
		})
	}
}

func TestPostgreSQLCorrectionSchedulerProviderFailuresAndBudget(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	enableCorrectionScheduler(t, f)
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

// 只开修正层时，互不相连的临时错误之间各有一次成功，每次都从 5 秒开始等；连着失败才加倍。
func TestPostgreSQLCorrectionSchedulerBackoffRestartsAfterSuccess(t *testing.T) {
	const rounds = 6
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	mock, err := upstreammock.New(upstreammock.Options{})
	requireCurationOK(t, err)
	enableCorrectionScheduler(t, f)
	// 请求内先短重试，含首次五次都失败才交给调度器暂停。
	exhaust := func(req schedulerRequest, want time.Duration) {
		t.Helper()
		for attempt := range 5 {
			if attempt > 0 {
				req = f.nextModel(t, "mock-model", false)
			}
			failure := schedulerHTTPFailure{status: http.StatusServiceUnavailable}
			if attempt < 4 {
				failure.retryAfter = "0"
			}
			req.fail <- failure
		}
		var p curation.ModelProgress
		schedulerWait(t, "临时错误后模型段暂停", func() bool {
			p = f.progress(t)
			return p.PauseKind != nil && p.Running == 0
		})
		if retry := f.clock.options().Now().Add(want); *p.PauseKind != "temporary" || p.RetryAt == nil || !p.RetryAt.Equal(retry) {
			t.Fatalf("应暂停到 %v，实际 %s、%v", retry, *p.PauseKind, p.RetryAt)
		}
		f.clock.now.Add(int64(want))
	}
	for round := range rounds {
		if round > 0 {
			release, _ := seedCorrectionRelease(t, f.application, f.rootID, fmt.Sprintf("后续目录 %d", round), "扫描专辑")
			projectCorrections(t, f.application, release)
		}
		exhaust(f.nextModel(t, "mock-model", false), 5*time.Second)
		correctionMockReply(t, mock, f.nextModel(t, "mock-model", false))
		schedulerWait(t, "恢复后修正完成", func() bool {
			return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == round+1
		})
	}
	release, _ := seedCorrectionRelease(t, f.application, f.rootID, "连续失败目录", "扫描专辑")
	projectCorrections(t, f.application, release)
	exhaust(f.nextModel(t, "mock-model", false), 5*time.Second)
	exhaust(f.nextModel(t, "mock-model", false), 10*time.Second)
	f.pause(t)
}

func TestPostgreSQLCorrectionSchedulerSSEFailureSetsTemporaryPause(t *testing.T) {
	f := newSchedulerFixture(t)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	enableCorrectionScheduler(t, f)
	const message = "Upstream service temporarily unavailable"
	// 流内错误帧是临时错误：请求内先短重试，含首次五次都失败才交给调度器暂停。
	for range 5 {
		req := f.nextModel(t, "mock-model", false)
		correctionRequestItems(t, req, 1)
		req.reply <- `data: {"choices":[{"index":0,"delta":{"content":"partial"}}]}` + "\n\n" +
			"event: error\n" + fmt.Sprintf(`data: {"error":{"message":%q,"code":"upstream_error"}}`, message) + "\n\n"
	}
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
	requireCurationRuleRequestCount(t, f, 5)
}

func TestPostgreSQLCorrectionSchedulerShelvesSingleOutputLimit(t *testing.T) {
	logger, logs := jsonLogger()
	f := newSchedulerFixtureWithLogger(t, logger, nil, nil)
	correctionSchedulerModel(t, f, "mock-model")
	schedulerCorrectionScopes(t, f, 1)
	enableCorrectionScheduler(t, f)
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
