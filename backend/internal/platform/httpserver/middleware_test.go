package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func Test中间件把请求语言写入上下文(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/v1/anything", nil)
	request.Header.Set("X-ROOMusic-Locale", "en")
	response := httptest.NewRecorder()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := Middleware(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := i18n.FromContext(r.Context()); got != i18n.En {
			t.Fatalf("请求上下文的语言 = %q，期望 %q", got, i18n.En)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("HTTP 状态码 = %d，期望 %d", response.Code, http.StatusNoContent)
	}
}

func TestRequestIDMiddlewareRejectsUnboundedInput(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	request.Header.Set("X-Request-ID", strings.Repeat("x", 65))
	response := httptest.NewRecorder()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := Middleware(logger, http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		responseWriter.WriteHeader(http.StatusNoContent)
	}))
	handler.ServeHTTP(response, request)
	if response.Header().Get("X-Request-ID") == strings.Repeat("x", 65) {
		t.Fatal("unbounded request ID was accepted")
	}
}

func TestRequestIDMiddlewareLogsCompletion(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/releases/{id}", func(w http.ResponseWriter, r *http.Request) {
		if got := r.PathValue("id"); got != "release-42" {
			t.Fatalf("path value = %q", got)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("ok"))
	})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/releases/release-42?token=secret", strings.NewReader("password=secret"))
	request.Header.Set("X-Request-ID", "req-test")
	request.AddCookie(&http.Cookie{Name: "roomusic_session", Value: "session-secret"})
	response := httptest.NewRecorder()
	Middleware(logger, mux).ServeHTTP(response, request)
	if response.Code != http.StatusCreated || response.Body.String() != "ok" {
		t.Fatalf("response = %d %q", response.Code, response.Body.String())
	}
	if response.Header().Get("X-Request-ID") != "req-test" {
		t.Fatal("request ID response header missing")
	}
	var event map[string]any
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
		t.Fatalf("decode log: %v (%s)", err, logs.String())
	}
	checks := map[string]any{
		"event":          "http.request.completed",
		"module":         "platform",
		"message":        "http request completed",
		"request_id":     "req-test",
		"method":         "GET",
		"route_template": "GET /api/v1/releases/{id}",
		"status":         float64(http.StatusCreated),
		"response_bytes": float64(2),
	}
	for key, want := range checks {
		if event[key] != want {
			t.Errorf("%s = %#v, want %#v", key, event[key], want)
		}
	}
	duration, ok := event["duration_ms"].(float64)
	if !ok || duration < 0 {
		t.Errorf("duration_ms = %#v, want non-negative number", event["duration_ms"])
	}
	if _, exists := event["actor_id"]; exists {
		t.Error("anonymous request unexpectedly has actor_id")
	}
	for _, secret := range []string{"token=secret", "password=secret", "session-secret"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("log contains sensitive value %q: %s", secret, logs.String())
		}
	}
}

func TestRequestIDMiddlewareLogsImplicitAndErrorResponses(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	Middleware(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/implicit":
			_, _ = w.Write([]byte("hello"))
		case "/error":
			http.Error(w, "bad", http.StatusBadRequest)
		}
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/implicit", nil))
	Middleware(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "bad", http.StatusBadRequest)
	})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/error", nil))
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d log events, want 2: %s", len(lines), logs.String())
	}
	for i, line := range lines {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("decode event %d: %v", i, err)
		}
		if event["event"] != "http.request.completed" {
			t.Errorf("event %d name = %#v", i, event["event"])
		}
		status := event["status"].(float64)
		if i == 0 && status != 200 {
			t.Errorf("implicit status = %v", status)
		}
		if i == 1 && status != 400 {
			t.Errorf("error status = %v", status)
		}
		if i == 1 && event["level"] != "WARN" {
			t.Errorf("error level = %#v", event["level"])
		}
	}
}

func TestRequestIDMiddlewareLogsCompletionWithClientCancellation(t *testing.T) {
	for _, tc := range []struct {
		name           string
		canceled       bool
		responseStatus int
		logStatus      int
		logLevel       string
	}{
		{"canceled_503", true, http.StatusServiceUnavailable, 499, "INFO"},
		{"active_503", false, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "ERROR"},
		{"canceled_200", true, http.StatusOK, http.StatusOK, "INFO"},
		{"canceled_404", true, http.StatusNotFound, http.StatusNotFound, "WARN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			request := httptest.NewRequest(http.MethodGet, "/api/v1/releases", nil)
			ctx, cancel := context.WithCancel(request.Context())
			defer cancel()
			response := httptest.NewRecorder()
			handler := Middleware(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.canceled {
					cancel()
				}
				w.WriteHeader(tc.responseStatus)
			}))
			handler.ServeHTTP(response, request.WithContext(ctx))

			if response.Code != tc.responseStatus {
				t.Errorf("response status = %d, want %d", response.Code, tc.responseStatus)
			}
			var event struct {
				Name   string `json:"event"`
				Status int    `json:"status"`
				Level  string `json:"level"`
			}
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
				t.Fatalf("decode completion log: %v (%s)", err, logs.String())
			}
			if event.Name != "http.request.completed" || event.Status != tc.logStatus || event.Level != tc.logLevel {
				t.Errorf("log = %q status %d level %s, want http.request.completed status %d level %s",
					event.Name, event.Status, event.Level, tc.logStatus, tc.logLevel)
			}
		})
	}
}

func TestRequestObservationActorID(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	obs := &requestObservation{}
	request = request.WithContext(context.WithValue(request.Context(), requestObservationKey{}, obs))
	Middleware(logger, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Context().Value(requestObservationKey{}).(*requestObservation).actorID = "user-123"
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(httptest.NewRecorder(), request)
	if !strings.Contains(logs.String(), `"actor_id":"user-123"`) {
		t.Fatalf("actor ID missing from log: %s", logs.String())
	}
}

func TestRequestIDMiddlewareNestedMuxUsesSafeLeafPattern(t *testing.T) {
	for _, tc := range []struct{ method, path, pattern string }{
		{"GET", "/api/v1/me/playlists/private-id/items?secret=hidden", "GET /api/v1/me/playlists/{playlist_id}/items"},
		{"POST", "/api/v1/me/playlists/private-id/items", "<unmatched>"},
		{"GET", "/api/v1/me/playlists/private-id/unknown", "<unmatched>"},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			var logs bytes.Buffer
			leaf := http.NewServeMux()
			leaf.HandleFunc("GET /api/v1/me/playlists/{playlist_id}/items", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
			RegisterAPIFallback(leaf, APINotFoundHandler(leaf))
			root := http.NewServeMux()
			root.Handle("/api/v1/me/playlists/", leaf)
			Middleware(slog.New(slog.NewJSONHandler(&logs, nil)), root).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tc.method, tc.path, nil))
			var entry map[string]any
			if err := json.Unmarshal(logs.Bytes(), &entry); err != nil {
				t.Fatal(err)
			}
			if entry["route_template"] != tc.pattern {
				t.Fatalf("pattern=%v want %s", entry["route_template"], tc.pattern)
			}
			for _, secret := range []string{"private-id", "secret=hidden"} {
				if strings.Contains(logs.String(), secret) {
					t.Fatalf("private URL leaked: %s", logs.String())
				}
			}
		})
	}
}
