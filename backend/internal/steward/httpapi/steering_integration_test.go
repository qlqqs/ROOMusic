package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLStewardQueuedMessages(t *testing.T) {
	f := newAPIFixture(t)
	ctx := t.Context()
	first, second, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		switch calls.Add(1) {
		case 1:
			io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"合成回答\"}}]}\n\n")
			w.(http.Flusher).Flush()
			close(first)
			select {
			case <-release:
				io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			case <-r.Context().Done():
			}
		case 2:
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			close(second)
			<-r.Context().Done()
		default:
			t.Error("收到意外的模型请求")
		}
	}))
	defer server.Close()
	f.configure(t, "admin", server.URL, "openai")
	id := f.conversation(t, "admin")
	path := c6Path(id)
	queuePath := path + "/queued-messages"
	body := map[string]any{
		"text":    "补充这张专辑",
		"context": map[string]any{"page": map[string]string{"kind": "other", "path": "/synthetic-page"}},
	}
	missingID := uuid.New()
	apiStatus(t, f.request("admin", http.MethodPost, queuePath, body), 409, "not_running")
	apiStatus(t, f.request("admin", http.MethodPost, c6Path(missingID)+"/queued-messages", body), 404, "not_found")
	apiStatus(t, f.request("admin", http.MethodDelete, queuePath+"/"+missingID, nil), 404, "not_found")
	apiStatus(t, f.request("admin", http.MethodPost, queuePath, map[string]string{"text": " "}), 400, "invalid_input")
	apiStatus(t, f.request("admin", http.MethodPost, queuePath, map[string]any{"text": "补充", "context": map[string]bool{"unknown": true}}), 400, "invalid_request")
	apiStatus(t, f.request("admin", http.MethodDelete, queuePath+"/invalid", nil), 400, "invalid_id")
	apiStatus(t, f.request("", http.MethodPost, queuePath, body), 401, "unauthorized")
	apiStatus(t, f.request("", http.MethodDelete, queuePath+"/"+missingID, nil), 401, "unauthorized")
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		path, body := queuePath, `{"text":"合成插话"}`
		if method == http.MethodDelete {
			path, body = queuePath+"/"+missingID, ""
		}
		req := c10Request(f, ctx, "admin", method, path, body)
		req.Header.Del("Origin")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, req)
		apiStatus(t, w, 403, "origin_required")
	}
	apiStatus(t, f.request("admin", http.MethodPut, "admin/steward/settings", map[string]bool{"members_enabled": true}), 200, "")
	apiStatus(t, f.request("other", http.MethodPost, queuePath, body), 404, "not_found")
	apiStatus(t, f.request("other", http.MethodDelete, queuePath+"/"+missingID, nil), 404, "not_found")
	apiStatus(t, f.request("admin", http.MethodPut, "admin/steward/settings", map[string]bool{"members_enabled": false}), 200, "")
	apiStatus(t, f.request("other", http.MethodPost, queuePath, body), 403, "steward_disabled")
	apiStatus(t, f.request("other", http.MethodDelete, queuePath+"/"+missingID, nil), 403, "steward_disabled")

	background, err := f.store.CreateCurationConversation(ctx, f.users["admin"], "合成后台会话", "synthetic-model")
	if err != nil {
		t.Fatal(err)
	}
	apiStatus(t, f.request("admin", http.MethodPost, c6Path(background.ID)+"/queued-messages", body), 409, "not_running")

	stream, done := httptest.NewRecorder(), make(chan struct{})
	defer f.api.supervisor.Cancel(id)
	go func() {
		defer close(done)
		f.handler.ServeHTTP(stream, c10Request(f, ctx, "admin", http.MethodPost, path+"/messages", `{"text":"查一张合成专辑"}`))
	}()
	c10Wait(t, first)
	queue := func(body map[string]any) runtime.QueuedInput {
		t.Helper()
		w := f.request("admin", http.MethodPost, queuePath, body)
		apiStatus(t, w, 202, "")
		var response struct {
			Queued runtime.QueuedInput `json:"queued"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		q := response.Queued
		if w.Header().Get("Content-Type") != "application/json" || !uuid.Valid(q.ID) || q.ID != strings.ToLower(q.ID) ||
			q.Text != body["text"] || q.QueuedAt.IsZero() || q.QueuedAt.Location().String() != "UTC" {
			t.Fatalf("入队响应无效：%s", w.Body)
		}
		return q
	}
	withdrawn := queue(map[string]any{"text": "请撤回"})
	w := f.request("admin", http.MethodDelete, queuePath+"/"+strings.ToUpper(withdrawn.ID), nil)
	apiStatus(t, w, 204, "")
	if w.Body.Len() != 0 {
		t.Errorf("撤回成功应为空响应：%s", w.Body)
	}
	apiStatus(t, f.request("admin", http.MethodDelete, queuePath+"/"+withdrawn.ID, nil), 404, "not_found")

	batch := []runtime.QueuedInput{queue(body)}
	if !strings.Contains(string(batch[0].Context), `"path":"/synthetic-page"`) {
		t.Errorf("入队响应缺少页面上下文：%s", batch[0].Context)
	}
	for range 4 {
		batch = append(batch, queue(map[string]any{"text": "补充曲目信息"}))
	}
	apiStatus(t, f.request("admin", http.MethodPost, queuePath, body), 409, "queue_full")
	close(release)
	c10Wait(t, second)
	apiStatus(t, f.request("admin", http.MethodDelete, queuePath+"/"+batch[0].ID, nil), 409, "already_accepted")

	pending := []string{
		queue(map[string]any{"text": "待退回甲"}).ID,
		queue(map[string]any{"text": "待退回乙"}).ID,
	}
	apiStatus(t, f.request("admin", http.MethodPost, path+"/cancel", nil), 200, "")
	c10Wait(t, done)
	assertDone(t, stream, runtime.EndCancelled)
	apiStatus(t, f.request("admin", http.MethodPost, queuePath, body), 409, "not_running")

	replay := f.request("admin", http.MethodGet, path+"/events", nil)
	assertDone(t, replay, runtime.EndCancelled)
	if replay.Body.String() != stream.Body.String() {
		t.Fatal("接回 SSE 与首次 SSE 不同")
	}
	events := c10Events(t, replay)
	var accepted []string
	var withdrawnIDs []string
	for i, e := range events {
		switch e.Type {
		case runtime.EventInputWithdrawn:
			withdrawnIDs = append(withdrawnIDs, e.QueuedID)
		case runtime.EventInputAccepted:
			accepted = append(accepted, e.QueuedID)
			if e.Step != 1 || !uuid.Valid(e.MessageID) {
				t.Errorf("并入事件缺少已完成的步数或消息 ID：%+v", e)
			}
		case runtime.EventInputReturned:
			if i != len(events)-2 || !slices.Equal(e.QueuedIDs, pending) {
				t.Errorf("退回应紧邻 done 并按入队顺序包含 %v，实际位置 %d，事件 %+v", pending, i, e)
			}
		}
	}
	var acceptedIDs []string
	for _, input := range batch {
		acceptedIDs = append(acceptedIDs, input.ID)
	}
	if !slices.Equal(accepted, acceptedIDs) || !slices.Equal(withdrawnIDs, []string{withdrawn.ID}) ||
		len(events) < 2 || events[len(events)-2].Type != runtime.EventInputReturned {
		t.Errorf("运行的并入、撤回或退回事件无效：%s", replay.Body)
	}
}
