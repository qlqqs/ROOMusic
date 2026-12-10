package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWriteStoreErrorLogsFailureOnlyForActiveRequest(t *testing.T) {
	for _, tc := range []struct {
		name     string
		canceled bool
	}{
		{"canceled", true},
		{"active", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			handlers := &Handlers{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			request := httptest.NewRequest(http.MethodGet, "/api/v1/steward/conversations", nil)
			ctx, cancel := context.WithCancel(request.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			response := httptest.NewRecorder()
			handlers.writeStoreError(response, request.WithContext(ctx), errors.New("store unavailable"))

			if response.Code != http.StatusServiceUnavailable {
				t.Errorf("response status = %d, want %d", response.Code, http.StatusServiceUnavailable)
			}
			if tc.canceled {
				if logs.Len() != 0 {
					t.Errorf("unexpected log for canceled request: %s", logs.String())
				}
				return
			}
			var event struct {
				Name  string `json:"event"`
				Level string `json:"level"`
			}
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil {
				t.Fatalf("decode failure log: %v (%s)", err, logs.String())
			}
			if event.Name != "steward.request.failed" || event.Level != "ERROR" {
				t.Errorf("log = %q level %s, want steward.request.failed level ERROR", event.Name, event.Level)
			}
		})
	}
}
