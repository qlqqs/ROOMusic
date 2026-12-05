package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

type localeRunRecorder chan runtime.RunParams

func (r localeRunRecorder) Run(_ context.Context, params runtime.RunParams, sink runtime.EventSink) error {
	r <- params
	params.Started()
	sink(runtime.Event{Type: runtime.EventDone, End: &runtime.RunEnd{Reason: runtime.EndCompleted}})
	return nil
}

func TestPostgreSQL管家前台和后台运行使用账号语言(t *testing.T) {
	f := newAPIFixture(t)
	if err := f.api.supervisor.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	recorded := make(localeRunRecorder, 2)
	f.api.WithSupervisor(runtime.NewSupervisor(t.Context(), recorded, f.api.logger))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("意外的模型请求：%s %s", r.Method, r.URL.Path)
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	f.allowEndpoint(t, server.URL)
	f.configure(t, "admin", server.URL, "openai")
	owner := f.users["admin"]

	for _, tc := range []struct {
		name, header string
		account      any
		want         i18n.Locale
	}{
		{"英文账号与中文请求", "zh-CN", "en", i18n.En},
		{"账号未设置与英文请求", "en", nil, i18n.ZhCN},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, err := f.db.ExecContext(ctx, `UPDATE users SET locale=$2 WHERE id=$1`, owner, tc.account); err != nil {
				t.Fatal(err)
			}
			chat := f.conversation(t, "admin")
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, "http://roomusic.test/api/v1/"+c6Path(chat)+"/messages",
				strings.NewReader(`{"text":"合成前台消息"}`))
			request.Header.Set("Origin", "http://roomusic.test")
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("X-ROOMusic-Locale", tc.header)
			request.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: f.tokens["admin"]})
			response := httptest.NewRecorder()
			f.handler.ServeHTTP(response, request)
			assertDone(t, response, runtime.EndCompleted)
			if params := <-recorded; params.Locale != tc.want || params.Background || params.ConversationID != chat {
				t.Errorf("前台运行语言 = %q，期望 %q（会话 %q，后台 %t）", params.Locale, tc.want, params.ConversationID, params.Background)
			}

			background, err := f.store.CreateCurationConversation(ctx, owner, "合成后台会话", "")
			if err != nil {
				t.Fatal(err)
			}
			run, err := f.api.StartBackground(i18n.WithLocale(ctx, i18n.Parse(tc.header)), BackgroundParams{
				UserID: owner, ConversationID: background.ID, Text: "合成后台消息",
			})
			if err != nil {
				t.Fatal(err)
			}
			if end, err := run.Wait(ctx); err != nil || end.Reason != runtime.EndCompleted {
				t.Fatalf("后台运行终态 = %+v，错误 = %v", end, err)
			}
			if params := <-recorded; params.Locale != tc.want || !params.Background || params.ConversationID != background.ID {
				t.Errorf("后台运行语言 = %q，期望 %q（会话 %q，后台 %t）", params.Locale, tc.want, params.ConversationID, params.Background)
			}
		})
	}
}
