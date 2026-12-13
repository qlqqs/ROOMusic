package app

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

const unavailableMusicBrainzID = "9634b40c-a111-493b-abae-015ce393854b"

const stewardBase = "/api/v1/me/steward"

type schedulerRequest struct {
	MaxCompletionTokens int    `json:"max_completion_tokens"`
	MaxTokens           int    `json:"max_tokens"`
	ReasoningEffort     string `json:"reasoning_effort"`
	Model               string
	ToolChoice          json.RawMessage `json:"tool_choice"`
	Tools               []struct {
		Type     string
		Function struct{ Name string }
	}
	Messages []struct {
		Role    string
		Content json.RawMessage
	}
	inputTokens int
	wire        []byte
	reply       chan string
	fail        chan schedulerHTTPFailure
}

type schedulerHTTPFailure struct {
	status        int
	retryAfter    string
	code, message string
}

func (q schedulerRequest) outputLimit() int {
	return max(q.MaxCompletionTokens, q.MaxTokens)
}

func (q schedulerRequest) tool(t *testing.T, name string, input any) {
	t.Helper()
	args, err := json.Marshal(input)
	requireCurationOK(t, err)
	call := map[string]any{"index": 0, "id": uuid.New(), "type": "function", "function": map[string]any{"name": name, "arguments": string(args)}}
	q.reply <- q.frame(t, map[string]any{"tool_calls": []any{call}}, "tool_calls")
}

func (q schedulerRequest) frame(t *testing.T, delta any, reason string) string {
	t.Helper()
	tokens := q.inputTokens
	if tokens == 0 {
		tokens = 13
	}
	raw, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}},
		"usage": map[string]int{"prompt_tokens": tokens, "completion_tokens": 7}})
	requireCurationOK(t, err)
	return "data: " + string(raw) + "\n\ndata: [DONE]\n\n"
}

func (q schedulerRequest) complete(t *testing.T) {
	t.Helper()
	q.reply <- q.frame(t, map[string]string{"content": "完成"}, "stop")
}

func (q schedulerRequest) selectCandidate(t *testing.T, itemID, externalID string) {
	t.Helper()
	if len(q.Tools) != 0 {
		t.Fatalf("第一档附带了工具：%+v", q.Tools)
	}
	decision := map[string]string{"item_id": itemID, "decision": "undetermined", "reason": "没有可核实的候选"}
	if externalID != "" {
		decision["decision"], decision["selected_id"] = "judge", externalID
	}
	raw, err := json.Marshal(map[string]any{"items": []any{decision}})
	requireCurationOK(t, err)
	q.reply <- q.frame(t, map[string]string{"content": string(raw)}, "stop")
}

func (q schedulerRequest) review(t *testing.T, decision string) {
	t.Helper()
	var content string
	requireCurationOK(t, json.Unmarshal(q.Messages[len(q.Messages)-1].Content, &content))
	var evidence struct {
		Items []struct {
			ID string `json:"item_id"`
		}
	}
	requireCurationOK(t, json.Unmarshal([]byte(content), &evidence))
	if len(evidence.Items) != 1 || !uuid.Valid(evidence.Items[0].ID) {
		t.Fatalf("审查收到的方案项 %s", content)
	}
	q.tool(t, "submit_review", map[string]any{"items": []any{map[string]any{"item_id": evidence.Items[0].ID, "decision": decision, "risk": "low", "reasons": []string{"合成审查理由"}}}})
}

type schedulerFixture struct {
	*curationFixture
	clock        *programClock
	requests     chan schedulerRequest
	requestCount atomic.Int32
	endpoint     string
	remote       b3RemoteRelease
}

func newSchedulerFixture(t *testing.T, opts ...Option) *schedulerFixture {
	t.Helper()
	return newSchedulerFixtureWithSources(t, nil, nil, opts...)
}

func newSchedulerFixtureWithSources(t *testing.T, lookup model.LookupQueue, fakeSource http.Handler, opts ...Option) *schedulerFixture {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelError}))
	return newSchedulerFixtureWithLogger(t, logger, lookup, fakeSource, opts...)
}

func newSchedulerFixtureWithLogger(t *testing.T, logger *slog.Logger, lookup model.LookupQueue, fakeSource http.Handler, opts ...Option) *schedulerFixture {
	t.Helper()
	f := &schedulerFixture{clock: newProgramClock(), requests: make(chan schedulerRequest), remote: b3NewRemoteRelease()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/mb/release/"+unavailableMusicBrainzID {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "合成资料源故障", http.StatusServiceUnavailable)
			return
		}
		if r.URL.Path == "/mb/release-group/"+f.remote.Group {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":%q,"title":"合成正式专辑","releases":[{"id":%q,"title":"合成正式专辑"}]}`, f.remote.Group, f.remote.ID)
			return
		}
		if r.URL.Path == "/mb/release/"+f.remote.ID {
			w.Header().Set("Content-Type", "application/json")
			f.remote.writeMusicBrainz(w)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/chat/completions") && r.URL.Path != "/v1/messages" {
			if fakeSource != nil {
				fakeSource.ServeHTTP(w, r)
			} else {
				http.NotFound(w, r)
			}
			return
		}
		q := schedulerRequest{reply: make(chan string, 1), fail: make(chan schedulerHTTPFailure, 1)}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		q.wire = raw
		if err := json.Unmarshal(raw, &q); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		f.requestCount.Add(1)
		select {
		case f.requests <- q:
		case <-r.Context().Done():
			return
		case <-t.Context().Done():
			return
		}
		select {
		case wire := <-q.reply:
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, wire)
		case failure := <-q.fail:
			if failure.retryAfter != "" {
				w.Header().Set("Retry-After", failure.retryAfter)
			}
			if failure.code == "" && failure.message == "" {
				http.Error(w, "合成模型服务暂不可用", failure.status)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(failure.status)
			fmt.Fprintf(w, `{"error":{"code":%q,"message":%q}}`, failure.code, failure.message)
		case <-r.Context().Done():
		case <-t.Context().Done():
		}
	}))
	t.Cleanup(server.Close)
	f.endpoint = server.URL
	src := func(path string) sources.Options {
		return sources.Options{BaseURL: server.URL + path, NewClient: b3HTTPClient(server), Limiter: sources.NewLimiter(0, nil, nil)}
	}
	opts = append([]Option{WithCurationModel(true, model.Options{Now: f.clock.options().Now, PollInterval: 20 * time.Millisecond, Lookup: lookup}),
		WithCurationSources(src("/mb"), coverartarchive.Options{BaseURL: server.URL + "/covers", NewClient: b3HTTPClient(server), Limiter: sources.NewLimiter(0, nil, nil), ManifestLimiter: sources.NewLimiter(0, nil, nil)}, src("/lyrics"))}, opts...)
	g := newGroupEnvironmentForApp(t, newIntegrationTestApplicationWithLogger(t, logger, opts...))
	f.curationFixture = &curationFixture{&operationsEnvironment{g}, curation.NewWriter(g.application.database, g.application.dataDirectory, nil)}
	return f
}

func (f *schedulerFixture) configure(t *testing.T, u *integrationTestUser) {
	t.Helper()
	resp := f.application.request(t, "PUT", stewardBase+"/settings", map[string]string{"endpoint": f.endpoint, "protocol": "openai", "model": "test-main", "review_model": "test-review"}, u, nil)
	if resp.Code != 200 {
		t.Fatalf("配置模型 HTTP %d %s", resp.Code, resp.Body)
	}
}

func (f *schedulerFixture) next(t *testing.T, review bool) schedulerRequest {
	t.Helper()
	want := "test-main"
	if review {
		want = "test-review"
	}
	return f.nextModel(t, want, review)
}

func (f *schedulerFixture) nextModel(t *testing.T, want string, review bool) schedulerRequest {
	t.Helper()
	select {
	case q := <-f.requests:
		if q.Model != want || (len(q.ToolChoice) > 0) != review || len(q.Messages) == 0 {
			t.Fatalf("请求模型=%q，tool_choice=%s，期望 %q", q.Model, q.ToolChoice, want)
		}
		return q
	case <-time.After(60 * time.Second):
		t.Fatalf("未收到模型请求（审查=%t）；后台工具 %s", review, f.modelToolResults(t))
		return schedulerRequest{}
	}
}

func (f *schedulerFixture) nextAfterPatrol(t *testing.T) schedulerRequest {
	t.Helper()
	for {
		q := f.next(t, false)
		if !slices.ContainsFunc(q.Tools, func(tool struct {
			Type     string
			Function struct{ Name string }
		}) bool {
			return tool.Function.Name == "submit_patrol"
		}) {
			return q
		}
		var content string
		requireCurationOK(t, json.Unmarshal(q.Messages[len(q.Messages)-1].Content, &content))
		items, _, err := metricsPendingItems(content)
		requireCurationOK(t, err)
		if len(items) != 1 || items[0].Kind != "name_patrol" {
			t.Fatalf("应收到一块巡检资料，得到 %+v", items)
		}
		response, err := (&metricsModel{}).patrolTool(items[0], nil)
		requireCurationOK(t, err)
		q.tool(t, response.name, response.args)
	}
}

func (f *schedulerFixture) modelToolResults(t *testing.T) string {
	t.Helper()
	return programString(t, f.application, `SELECT coalesce(json_agg(r)::text,'[]') FROM (
		SELECT calls.tool_name,calls.status,calls.error_code,calls.output FROM steward_tool_calls calls
		JOIN steward_messages m ON m.id=calls.message_id JOIN steward_conversations c ON c.id=m.conversation_id
		WHERE c.kind='curation' ORDER BY c.created_at DESC,m.sequence DESC,calls.position DESC LIMIT 8
	) r`)
}

func (f *schedulerFixture) progress(t *testing.T) curation.ModelProgress {
	t.Helper()
	body, err := f.application.app.curation.ReadProgress(t.Context())
	requireCurationOK(t, err)
	return body.Model
}

func (f *schedulerFixture) pending(t *testing.T, target string) curation.PendingItem {
	t.Helper()

	candidates, err := json.Marshal([]map[string]string{{"external_id": f.remote.ID}})
	requireCurationOK(t, err)
	requireCurationOK(t, curation.UpsertPendingItem(t.Context(), f.application.database, curation.PendingItem{
		TargetID: target, Kind: "release_match", RuleVersion: program.StoredRuleVersion, InputDigest: modelDigestForTarget(t, f, target),
		Evidence: []byte(`{"title":"合成资料"}`), Candidates: candidates, Conflicts: []byte(`["search_only"]`),
	}))
	id := programString(t, f.application, `SELECT id FROM curation_pending_items WHERE target_id=$1 AND kind='release_match' AND status<>'resolved'`, target)
	return f.item(t, id)
}

func (f *schedulerFixture) verification(t *testing.T, target string) curation.PendingItem {
	t.Helper()
	id := queueModelVerification(t, f, "verify_name", curation.VerificationCandidate{
		ReleaseID: target, Field: "title", Before: "合成原标题", After: "合成原标题甲", Structure: true,
	})
	return f.item(t, id)
}

func modelDigestForTarget(t *testing.T, f *schedulerFixture, target string) string {
	t.Helper()
	rows, err := catalog.LoadCurationEvidence(t.Context(), f.application.database, []string{target}, f.writer.ArtworkExists)
	requireCurationOK(t, err)
	return program.ReleaseDigest(rows[target])
}

func (f *schedulerFixture) item(t *testing.T, id string) curation.PendingItem {
	t.Helper()
	item, err := f.writer.PendingItem(t.Context(), id)
	requireCurationOK(t, err)
	return item
}

func schedulerWait(t *testing.T, description string, condition func() bool) {
	t.Helper()
	end := time.Now().Add(60 * time.Second)
	for !condition() {
		if time.Now().After(end) {
			t.Fatalf("等待超时：%s", description)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *schedulerFixture) pause(t *testing.T) {
	t.Helper()
	_, err := f.writer.SetPaused(t.Context(), f.admin.id, true)
	requireCurationOK(t, err)
}

func TestPostgreSQLCurationModelStartsCurationConversation(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	var ids []string
	for i := 0; i < 6; i++ {
		target, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: fmt.Sprintf("合成发行 %d", i), artist: "合成艺人", tracks: []string{"present"}})
		item := f.verification(t, target)
		ids = append(ids, item.ID)
	}
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
	request := f.next(t, false)
	first := f.item(t, ids[0])
	store := runtime.NewStore(f.application.database)
	detail, err := store.GetConversation(t.Context(), f.admin.id, first.ConversationID)
	requireCurationOK(t, err)
	if c := detail.Conversation; c.Kind != "curation" || c.Mode != "steward" || c.UserID != f.admin.id || len(detail.Messages) != 1 || detail.Messages[0].Role != "user" {
		t.Fatalf("自动整理会话 %+v", detail)
	}
	for i, id := range ids {
		item := f.item(t, id)
		inBatch := i < 5
		if strings.Contains(string(detail.Messages[0].Content), id) != inBatch || (item.Status == "in_progress" && item.ConversationID == first.ConversationID) != inBatch {
			t.Fatalf("第 %d 项 %+v，首条消息 %s", i, item, detail.Messages[0].Content)
		}
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM steward_conversations`)
	f.pause(t)
	request.complete(t)
}

func TestPostgreSQL后台整理会话标题使用账号语言(t *testing.T) {
	for _, tc := range []struct {
		name               string
		locale             any
		automatic, artists string
	}{
		{"英文账号", "en", "Curation 01-02 15:04", "Curate artists"},
		{"账号未设置语言", nil, "自动整理 01-02 15:04", "整理艺人"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("自动整理", func(t *testing.T) {
				f := newSchedulerFixture(t)
				f.clock.now.Store(time.Date(2026, time.January, 2, 15, 4, 0, 0, time.UTC).UnixNano())
				mustExec(t, f.application, `UPDATE users SET locale=$2 WHERE id=$1`, f.admin.id, tc.locale)
				f.configure(t, &f.admin)
				item := f.verification(t, f.a)
				f.enable(t)
				request := f.next(t, false)
				requireCurationConversationTitle(t, f.curationFixture, f.item(t, item.ID).ConversationID, tc.automatic)
				f.pause(t)
				request.complete(t)
			})

			t.Run("艺人整理", func(t *testing.T) {
				f := newControlledArtistWebSearch(t, nil)
				mustExec(t, f.application, `UPDATE users SET locale=$2 WHERE id=$1`, f.admin.id, tc.locale)
				artist := f.addArtist(t, "合成待整理艺人")
				item := f.startArtist(t, artist)
				request := f.next(t, false)
				requireCurationConversationTitle(t, f.curationFixture, f.artistItem(t, artist).ConversationID, tc.artists)
				request.tool(t, "shelve_pending_item", map[string]string{"item_id": item.ID, "reason": "没有身份候选"})
				f.waitArtistResolution(t, item.ID, "no_result")
			})
		})
	}
}

func requireCurationConversationTitle(t *testing.T, f *curationFixture, id, want string) {
	t.Helper()
	detail, err := runtime.NewStore(f.application.database).GetConversation(t.Context(), f.admin.id, id)
	requireCurationOK(t, err)
	if detail.Conversation.Title != want {
		t.Errorf("后台会话 %s 标题 = %q，期望 %q", id, detail.Conversation.Title, want)
	}
}

func TestPostgreSQLCurationModelShelveAndReopen(t *testing.T) {
	f := newSchedulerFixture(t)
	item := f.pending(t, f.a)
	conversation := modelConversation(t, f.curationFixture)
	modelClaim(t, f.curationFixture, conversation, item)
	requireCurationOK(t, f.writer.ShelvePendingItem(t.Context(), item.ID, conversation, "历史搁置项"))
	requireCurationOK(t, curation.UpsertPendingItem(t.Context(), f.application.database, item))
	if got := f.item(t, item.ID); got.Status != "shelved" {
		t.Fatalf("证据相同后 %+v", got)
	}
	mustExec(t, f.application, `UPDATE releases SET barcode='123456789012' WHERE id=$1`, f.a)
	refreshFixtureLayers(t, f.application, f.a)
	again := f.pending(t, f.a)
	if again.ID != item.ID || again.Status != "waiting_model" || again.ShelvedReason != nil || again.Attempts != 0 {
		t.Fatalf("证据变化后 %+v", again)
	}
}

func TestPostgreSQLCurationModelUnhandledThreeTimes(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	item := f.verification(t, f.a)
	f.enable(t)
	seen := map[string]bool{}
	for i := 0; i < 3; i++ {
		q := f.next(t, false)
		got := f.item(t, item.ID)
		if got.Attempts != 0 || got.EmptyCount != i || got.Status != "in_progress" || seen[got.ConversationID] {
			t.Fatalf("第 %d 次领取 %+v", i+1, got)
		}
		seen[got.ConversationID] = true
		q.complete(t)
		if i < 2 {
			schedulerWait(t, "空答后等待重试", func() bool { return f.item(t, item.ID).NextAttemptAt != nil })
			f.clock.now.Store(f.item(t, item.ID).NextAttemptAt.UnixNano())
		}
	}
	schedulerWait(t, "连续三次空答后搁置", func() bool { return f.item(t, item.ID).Status == "shelved" })
	got := f.item(t, item.ID)
	if got.Attempts != 0 || got.EmptyCount != 3 || got.ShelvedReason == nil || *got.ShelvedReason != "模型没给出结果" {
		t.Fatalf("空答计次或结案原因错误：%+v", got)
	}
	// 即使历史项保留旧分流字段，调度器也不会领取识别项。
	for _, route := range []string{"lookup", "web"} {
		t.Run(route, func(t *testing.T) {
			target, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: "历史路线 " + route, artist: "合成艺人", tracks: []string{"present"}})
			item := modelRouteFixture(t, f, f.pending(t, target), route)
			items, err := f.writer.ClaimPendingItems(t.Context(), modelConversation(t, f.curationFixture), f.clock.options().Now(), 10)
			requireCurationOK(t, err)
			if len(items) != 0 || f.item(t, item.ID).Status != "waiting_route" {
				t.Fatalf("已停用的路线 %s 不应领取合成识别项：%+v", route, items)
			}
		})
	}
}

func TestPostgreSQLCurationModelConcurrency(t *testing.T) {
	clock := newProgramClock()
	f := newSchedulerFixture(t, WithCurationModel(true, model.Options{Now: clock.options().Now, PollInterval: 20 * time.Millisecond, BatchSize: 1}))
	f.clock = clock
	f.configure(t, &f.admin)
	first := f.verification(t, f.a)
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
	initial := f.next(t, false)
	requireCurationRuleItems(t, initial, first.ID)
	var queued []curation.PendingItem
	for _, label := range []string{"核对二", "核对三", "核对四", "等候补位"} {
		queued = append(queued, curationRuleVerification(t, f, label))
	}
	if p := f.progress(t); p.Running != 1 || p.Concurrency != 1 || p.Items.WaitingModel != 4 {
		t.Fatalf("调整前应有一个在途项和四个待领项：%+v", p)
	}
	f.update(t, "PUT", curationBase+"/settings", map[string]int{"model_concurrency": 4})
	var active [3]schedulerRequest
	for i := range active {
		active[i] = f.next(t, false)
	}
	if p := f.progress(t); p.Running != 4 || p.Concurrency != 4 || p.Items.WaitingModel != 1 {
		t.Fatalf("调高并发后应有四个在途项：%+v", p)
	}
	f.update(t, "PUT", curationBase+"/settings", map[string]int{"model_concurrency": 1})
	initial.keepName(t, first.ID, "合成核对保留原名")
	modelWaitResolution(t, f, first.ID, "kept")
	schedulerWait(t, "调低并发后保留三个在途项", func() bool {
		return f.progress(t).Running == 3
	})
	last := queued[len(queued)-1]
	if p := f.item(t, last.ID); p.Status != "waiting_model" || p.ConversationID != "" {
		t.Fatalf("调低并发后提前补位：%+v", p)
	}
	f.update(t, "PUT", curationBase+"/settings", map[string]int{"model_concurrency": 4})
	resumed := f.next(t, false)
	requireCurationRuleItems(t, resumed, last.ID)
	f.pause(t)
	resumed.complete(t)
	for _, request := range active {
		request.complete(t)
	}
}

func curationRulePending(t *testing.T, f *schedulerFixture, label string) curation.PendingItem {
	t.Helper()
	target, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{
		title: "合成标题 " + label, artist: "合成艺人 " + label, tracks: []string{"present"},
	})
	return f.pending(t, target)
}

func curationRuleVerification(t *testing.T, f *schedulerFixture, label string) curation.PendingItem {
	t.Helper()
	target, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{
		title: "合成标题 " + label, artist: "合成艺人 " + label, tracks: []string{"present"},
	})
	return f.verification(t, target)
}

func curationRulePrompt(t *testing.T, request schedulerRequest) string {
	t.Helper()
	var prompt string
	requireCurationOK(t, json.Unmarshal(request.Messages[len(request.Messages)-1].Content, &prompt))
	return prompt
}

func requireCurationRuleItems(t *testing.T, request schedulerRequest, want ...string) {
	t.Helper()
	prompt := curationRulePrompt(t, request)
	items, found, err := metricsPendingItems(prompt)
	requireCurationOK(t, err)
	var ids []string
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	if !found || !slices.Equal(ids, want) {
		t.Fatalf("请求项=%v，期望 %v", ids, want)
	}
}

func (q schedulerRequest) keepName(t *testing.T, id, reason string) {
	t.Helper()
	reply, err := json.Marshal(map[string][]curation.VerificationInput{
		"items": {{ItemID: id, Verdict: "keep", Reason: reason}},
	})
	requireCurationOK(t, err)
	q.reply <- q.frame(t, map[string]string{"content": string(reply)}, "stop")
}

func TestPostgreSQLCurationModelRulesPartialReply(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	a, b := f.verification(t, f.a), f.verification(t, f.b)
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
	const reason = "合成曲序证据无法区分两个候选"
	first := f.next(t, false)
	requireCurationRuleItems(t, first, a.ID, b.ID)
	first.keepName(t, a.ID, reason)
	modelWaitResolution(t, f, a.ID, "kept")
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND evidence->>'decision_reason'=$2 AND attempts=1 AND empty_count=0`, a.ID, reason)

	for i, seconds := range []int{5, 10, 0} {
		count := i + 1
		schedulerWait(t, "只有缺答项累加空答", func() bool { return f.item(t, b.ID).EmptyCount == count })
		p := f.item(t, b.ID)
		b3RequireCount(t, f.application, 1, `SELECT cardinality(streak_items) FROM curation_model_state`)
		if p.Attempts != 0 || p.SingleRequest {
			t.Fatalf("空答未经模型回答且不触发拆单：%+v", p)
		}
		if seconds == 0 {
			if p.Status != "shelved" || p.NextAttemptAt != nil || p.ShelvedReason == nil || *p.ShelvedReason != "模型没给出结果" {
				t.Fatalf("第三次空答应该结案：%+v", p)
			}
			break
		}
		deadline := f.clock.options().Now().Add(time.Duration(seconds) * time.Second)
		if p.Status != "waiting_model" || p.NextAttemptAt == nil || !p.NextAttemptAt.Equal(deadline) {
			t.Fatalf("第 %d 次空答后应在 %v 再试：%+v", count, deadline, p)
		}
		f.clock.now.Store(deadline.UnixNano())
		next := f.next(t, false)
		requireCurationRuleItems(t, next, b.ID)
		next.complete(t)
	}
	requireCurationRuleRequestCount(t, f, 3)
}

func TestPostgreSQLCurationModelRulesFailureStreak(t *testing.T) {
	for _, tc := range []struct {
		name, pause string
		failure     curation.ModelFailure
	}{
		{"相同拒绝", "configuration", curation.ModelFailure{Class: "request_rejected", Status: 400, Code: "invalid_request_error", Message: "输入  类型错误 req-123"}},
		{"不同项首次空答", "empty_replies", curation.ModelFailure{Class: "empty_reply"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := newProgramClock()
			f := newSchedulerFixture(t, WithCurationModel(false, model.Options{Now: clock.options().Now}))
			f.configure(t, &f.admin)
			f.enable(t)
			if p := f.progress(t); !p.Configured || p.Model != "test-main" {
				t.Fatalf("应从已保存设置同步配置代次：%+v", p)
			}
			state, err := f.writer.ModelState(t.Context())
			requireCurationOK(t, err)
			config := state.ConfigKey
			requireState := func(wantSize int, wantPause string) {
				t.Helper()
				b3RequireCount(t, f.application, wantSize, `SELECT cardinality(streak_items) FROM curation_model_state`)
				state, err := f.writer.ModelState(t.Context())
				requireCurationOK(t, err)
				if wantPause == "" && state.Pause != nil || wantPause != "" && (state.Pause == nil || *state.Pause != wantPause) {
					t.Fatalf("连续 %d 项，期望暂停 %q，实际 %+v", wantSize, wantPause, state)
				}
			}
			newClaim := func() (string, curation.PendingItem) {
				t.Helper()
				label := uuid.New()
				target, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: "合成发行 " + label, artist: "合成艺人 " + label, tracks: []string{"present"}})
				item := modelPending(t, f.curationFixture, target, "release_match", label)
				conversation := modelConversation(t, f.curationFixture)
				return conversation, modelClaim(t, f.curationFixture, conversation, item)
			}
			finish := func(failure curation.ModelFailure) {
				t.Helper()
				conversation, item := newClaim()
				requireCurationOK(t, f.writer.FailModelItems(t.Context(), config, conversation, []curation.PendingItem{item}, failure, clock.options().Now()))
			}
			if tc.failure.Class == "request_rejected" {
				finish(tc.failure)
				finish(tc.failure)
				other := tc.failure
				other.Message = "不同原因"
				finish(other)
				requireState(1, "")
			}
			finish(tc.failure)
			conversation, answer := newClaim()
			answerCtx := curation.WithModelConfig(t.Context(), config)
			requireCurationOK(t, f.writer.FinishUndetermined(answerCtx, answer, conversation, "合成结案理由"))
			requireState(0, "")

			for range 8 {
				finish(tc.failure)
			}
			conversation, item := newClaim()
			failure := tc.failure
			if failure.Class == "request_rejected" {
				failure.Message = "输入 类型错误 req-456"
			}
			results := make(chan error, 2)
			for range 2 {
				go func() {
					results <- f.writer.FailModelItems(t.Context(), config, conversation, []curation.PendingItem{item}, failure, clock.options().Now())
				}()
			}
			for range 2 {
				requireCurationOK(t, <-results)
			}
			requireState(9, "")
			finish(tc.failure)
			requireState(10, tc.pause)
			progress := requireCurationRulePause(t, f, tc.pause, nil)
			if tc.pause == "empty_replies" && (progress.ReasonDetail == nil || *progress.ReasonDetail != "模型没有按要求的格式提交结果" || !progress.CanRetry) {
				t.Fatalf("十项首次空答应显示更换模型提示和重试入口：%+v", progress)
			}
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_pending_items WHERE status <> 'resolved' AND attempts<>0`)
			_, err = f.writer.SyncModelConfig(t.Context(), "new-config", "new-model")
			requireCurationOK(t, err)
			requireState(0, "")
			requireCurationOK(t, f.writer.SetModelFailure(t.Context(), config,
				curation.ModelFailure{Class: "configuration", Status: 401, Code: "invalid_api_key"}, clock.options().Now()))
			requireState(0, "")
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_pending_items WHERE status<>'resolved' AND (status<>'waiting_model' OR empty_count<>0 OR model_stop_code IS NOT NULL)`)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND attempts=1 AND resolution='undetermined'`, answer.ID)
		})
	}
}

func TestPostgreSQLCurationModelRulesBatch400(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure schedulerHTTPFailure
	}{
		{"普通400拆单", schedulerHTTPFailure{status: 400, code: "invalid_request_error", message: "合成批请求被拒"}},
		{"欠费400不拆", schedulerHTTPFailure{status: 400, code: "insufficient_balance", message: "余额不足"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSchedulerFixture(t)
			f.configure(t, &f.admin)
			a, b := f.verification(t, f.a), f.verification(t, f.b)
			// 批拒绝时仍可判断当前名额是否已经释放。
			f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
			first := f.next(t, false)
			requireCurationRuleItems(t, first, a.ID, b.ID)
			first.fail <- tc.failure
			if tc.failure.code == "insufficient_balance" {
				next := f.clock.options().Now().Add(time.Hour)
				requireCurationRulePause(t, f, "provider_quota", &next)
				requireCurationRuleRequestCount(t, f, 1)
				b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_pending_items WHERE id IN ($1,$2) AND NOT single_request AND attempts=0 AND status='waiting_model'`, a.ID, b.ID)
				return
			}

			single := f.next(t, false)
			requireCurationRuleItems(t, single, a.ID)
			if !f.item(t, a.ID).SingleRequest || !f.item(t, b.ID).SingleRequest {
				t.Fatal("批拒绝后的两个原项都应记录持久化的单发标记")
			}
			single.fail <- tc.failure
			peer := f.next(t, false)
			requireCurationRuleItems(t, peer, b.ID)
			rejected := f.item(t, a.ID)
			if rejected.Status != "shelved" || rejected.Attempts != 0 || rejected.ShelvedReason == nil || !strings.Contains(*rejected.ShelvedReason, "模型拒绝了请求") {
				t.Fatalf("单项拒绝应终止该项且允许同批另一项继续：%+v", rejected)
			}
			peer.keepName(t, b.ID, "合成候选没有足够证据")
			modelWaitResolution(t, f, b.ID, "kept")
			requireCurationRuleRequestCount(t, f, 3)
		})
	}
}

func curationRuleCandidates(t *testing.T, f *schedulerFixture, item curation.PendingItem, scores []int, titleSize int) []program.Candidate {
	t.Helper()
	candidates := make([]program.Candidate, len(scores))
	for i, score := range scores {
		id := uuid.New()
		candidates[i] = program.Candidate{ExternalID: id, Score: float64(score), Release: &sources.Release{
			ID: id, Complete: true, Title: strings.Repeat("中日한", titleSize),
			Media: []sources.Medium{{Position: 1, Tracks: []sources.Track{{Position: 1, Title: "合成首曲"}, {Position: 2, Title: "合成次曲"}}}},
		}}
	}
	raw, err := json.Marshal(candidates)
	requireCurationOK(t, err)
	mustExec(t, f.application, `UPDATE curation_pending_items SET candidates=$2 WHERE id=$1`, item.ID, raw)
	return candidates
}

func TestPostgreSQLCurationModelRulesBatchPacking(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	a, long := f.verification(t, f.a), f.verification(t, f.b)
	short := curationRuleVerification(t, f, "补足首批")
	for _, tc := range []struct {
		item curation.PendingItem
		size int
	}{{a, 6400}, {long, 7000}, {short, 30}} {
		mustExec(t, f.application, `UPDATE curation_pending_items SET evidence=evidence||jsonb_build_object('note',$2::text) WHERE id=$1`,
			tc.item.ID, strings.Repeat("中日한", tc.size))
	}
	// 两个长项的正文合计估算为 40200 个 token，单项仍有容纳系统提示和核对依据的余量。
	const budget = 38000
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1, "max_request_tokens": budget, "daily_token_limit": nil})
	first := f.next(t, false)
	requireCurationRuleItems(t, first, a.ID, short.ID)
	if first.outputLimit() != 0 || len(first.Tools) != 0 {
		t.Fatalf("仅设输入预算的核对请求应省略输出上限及工具：%d/%v", first.outputLimit(), first.Tools)
	}
	first.answerItems(t,
		curation.VerificationInput{ItemID: a.ID, Verdict: "keep", Reason: "保留原名"},
		curation.VerificationInput{ItemID: short.ID, Verdict: "keep", Reason: "保留原名"},
	)
	second := f.next(t, false)
	requireCurationRuleItems(t, second, long.ID)
	second.keepName(t, long.ID, "保留原名")
	modelWaitResolution(t, f, long.ID, "kept")
}

func (f *schedulerFixture) setModelWindow(t *testing.T, window int64) {
	t.Helper()
	mustExec(t, f.application, `UPDATE steward_user_settings SET probe_result=$2::jsonb,probed_at=now() WHERE user_id=$1`,
		f.admin.id, fmt.Sprintf(`{"protocol":"openai","tool_support":"supported","models":[{"id":"test-main","context_length":%d}]}`, window))
}

func TestPostgreSQLCurationModelContextBudget(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	f.setModelWindow(t, 32768)
	first, second := f.verification(t, f.a), f.verification(t, f.b)
	long := curationRuleVerification(t, f, "超出实际单次上限")
	for _, item := range []struct {
		id   string
		size int
	}{{first.ID, 16000}, {second.ID, 16000}, {long.ID, 29000}} {
		mustExec(t, f.application, `UPDATE curation_pending_items SET evidence=evidence||jsonb_build_object('note',$2::text) WHERE id=$1`,
			item.id, strings.Repeat("字", item.size))
	}
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1, "max_request_tokens": 272000, "daily_token_limit": nil})
	for _, item := range []curation.PendingItem{first, second} {
		request := f.next(t, false)
		requireCurationRuleItems(t, request, item.ID)
		request.keepName(t, item.ID, "保留原名")
		modelWaitResolution(t, f, item.ID, "kept")
	}
	schedulerWait(t, "超出封顶预算的单项应停项", func() bool { return f.item(t, long.ID).Status == "shelved" })
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND model_stop_code='content_too_long'
		AND shelved_reason='内容超过单次发送上限（28672 token）'
		AND shelved_reason_en='The content exceeds the per-request limit (28672 tokens).'`, long.ID)
	requireCurationRuleRequestCount(t, f, 2)

	for _, tc := range []struct {
		locale, hint string
	}{
		{"zh-CN", "模型上下文 32768 token，单次实际最多发送 28672 token。"},
		{"en", "The model's context window is 32768 tokens. You can send up to 28672 tokens per request."},
	} {
		w := f.application.request(t, http.MethodGet, curationBase+"/progress", nil, &f.admin, map[string]string{"X-ROOMusic-Locale": tc.locale})
		requireStewardAPIStatus(t, w, 200)
		modelView := decodeJSONMap(t, w)["model"].(map[string]any)
		if modelView["context_window"] != float64(32768) || modelView["request_budget"] != float64(28672) || modelView["context_hint"] != tc.hint {
			t.Errorf("%s 整理进度：%+v", tc.locale, modelView)
		}
	}
}

func TestPostgreSQLCurationModelRulesTrimCandidates(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	item := f.pending(t, f.a)
	curationRuleCandidates(t, f, item, []int{10, 90, 90, 70}, 900)
	f.enable(t)
	items, err := f.writer.SelectionItems(t.Context(), f.clock.options().Now(), 10, nil)
	requireCurationOK(t, err)
	if len(items) != 0 {
		t.Fatalf("规则 111 不应调度旧识别项：%+v", items)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND jsonb_array_length(candidates)=4`, item.ID)
	requireCurationRuleRequestCount(t, f, 0)
}

func TestPostgreSQLCurationModelRulesLongInputReopens(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	item := f.verification(t, f.a)
	mustExec(t, f.application, `UPDATE curation_pending_items SET evidence=evidence||jsonb_build_object('note',$2::text) WHERE id=$1`,
		item.ID, strings.Repeat("中日한", 1800))
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1, "max_request_tokens": 1500})
	schedulerWait(t, "单项仍超长，应在建会话前搁置", func() bool { return f.item(t, item.ID).Status == "shelved" })
	got := f.item(t, item.ID)
	if got.ShelvedReason == nil || *got.ShelvedReason != "内容超过单次发送上限（1500 token）" || got.Attempts != 0 || got.EmptyCount != 0 {
		t.Fatalf("单项超长状态错误：%+v", got)
	}
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM steward_conversations WHERE kind='curation'`)
	requireCurationRuleRequestCount(t, f, 0)
	f.update(t, "PUT", curationBase+"/settings", map[string]int{"max_request_tokens": 128000})
	reopened := f.next(t, false)
	requireCurationRuleItems(t, reopened, item.ID)
	reopened.keepName(t, item.ID, "保留原名")
	modelWaitResolution(t, f, item.ID, "kept")
}

func TestPostgreSQLCurationModelRulesDirectoryAndPriority(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	f.update(t, "PUT", curationBase+"/settings", map[string]string{"model": "curation-override"})
	match := f.pending(t, f.a)
	verify := queueModelVerification(t, f, "verify_name", curation.VerificationCandidate{
		ReleaseID: f.b, Field: "title", Before: "原题", After: "原提", Structure: true,
	})
	var directory []string
	for i := range 6 {
		label := fmt.Sprintf("同目录%d", i)
		target, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: label, artist: "艺人" + label, tracks: []string{"present"}})
		p := modelPending(t, f.curationFixture, target, "local_cleanup", label)
		mustExec(t, f.application, `UPDATE curation_pending_items SET evidence=jsonb_build_object('directory_key','合成目录') WHERE id=$1`, p.ID)
		directory = append(directory, p.ID)
	}
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
	wholeDirectory := f.nextModel(t, "curation-override", false)
	requireCurationRuleItems(t, wholeDirectory, directory...)
	wholeDirectory.complete(t)
	verification := f.nextModel(t, "curation-override", false)
	requireCurationRuleItems(t, verification, verify)
	if p := f.item(t, match.ID); p.Status != "waiting_model" || p.ConversationID != "" {
		t.Fatalf("应跳过旧识别项：%+v", p)
	}
	verification.complete(t)
}

func TestPostgreSQLCurationModelRulesTargetMutualExclusion(t *testing.T) {
	clock := newProgramClock()
	f := newSchedulerFixture(t, WithCurationModel(true, model.Options{Now: clock.options().Now, PollInterval: 20 * time.Millisecond, BatchSize: 1}))
	f.clock = clock
	f.configure(t, &f.admin)
	first := f.verification(t, f.a)
	conflicting := queueModelVerification(t, f, "verify_name", curation.VerificationCandidate{
		ReleaseID: f.a, Field: "album_artist", Before: "原题", After: "原提", Structure: true,
	})
	peer := f.verification(t, f.b)
	waiting := curationRuleVerification(t, f, "并发上限后的发行")
	f.enableWithSettings(t, map[string]any{"model_concurrency": 2})

	a, b := f.next(t, false), f.next(t, false)
	if strings.Contains(curationRulePrompt(t, a), peer.ID) {
		a, b = b, a
	}
	requireCurationRuleItems(t, a, first.ID)
	requireCurationRuleItems(t, b, peer.ID)
	p := f.progress(t)
	if p.Running != 2 || p.Concurrency != 2 || f.item(t, conflicting).Status != "waiting_model" || f.item(t, waiting.ID).Status != "waiting_model" {
		t.Fatalf("同发行核对应等待其在途判断，并且并发最多两个：%+v", p)
	}
	requireCurationRuleRequestCount(t, f, 2)
	a.keepName(t, first.ID, "合成候选证据不足")
	modelWaitResolution(t, f, first.ID, "kept")
	third := f.next(t, false)
	requireCurationRuleItems(t, third, conflicting)
	third.keepName(t, conflicting, "同一发行的前序项已完成")
	verification := f.next(t, false)
	requireCurationRuleItems(t, verification, waiting.ID)
	verification.complete(t)
	b.keepName(t, peer.ID, "合成证据不足")
	modelWaitResolution(t, f, peer.ID, "kept")
}
