package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLStewardStructuredFilterMemberErrorMessage(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin, member := app.createUser(t, "admin"), app.createUser(t, "user")
	f := newStewardAPIFixture(t, app, admin)
	settings, err := f.store.GetUserSettings(t.Context(), admin.id)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := url.Parse(settings.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(endpoint.Port())
	if err != nil {
		t.Fatal(err)
	}
	requireStewardAPIStatus(t, app.request(t, http.MethodPost, "/api/v1/admin/steward/egress-allowlist", map[string]any{
		"host": endpoint.Hostname(), "port": port,
	}, &admin, nil), http.StatusOK)
	requireStewardAPIStatus(t, app.request(t, http.MethodPut, "/api/v1/me/steward/settings", map[string]string{
		"endpoint": settings.Endpoint, "protocol": "openai", "model": "parity-main", "key": "synthetic-structured-filter-key",
	}, &member, nil), http.StatusOK)
	f.admin = member

	for _, tc := range []struct {
		name, field string
		value       any
	}{
		{"list_albums", "album.source.title", "scan"},
		{"list_albums", "album.mb_match", "release_group"},
		{"list_albums", "album.latest_scan_added", false},
		{"search_library", "track.source.title", "model"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			conditions := []map[string]any{{"field": tc.field, "op": "eq", "value": tc.value}}
			if tc.field == "album.mb_match" {
				conditions = append([]map[string]any{{"field": "album.added_at", "op": "gt", "value": "2026-01-01T00:00:00Z"}}, conditions...)
			}
			input := map[string]any{"where": map[string]any{"all": conditions}}
			if tc.name == "search_library" {
				input["type"] = "tracks"
			}
			conversation := f.conversation(t, "assistant")
			response := f.askTool(t, conversation, tc.name, input)
			finished := stewardAPIEvent(t, response, func(e runtime.Event) bool { return e.ToolFinished != nil }).ToolFinished
			var failure struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(finished.Output, &failure); err != nil {
				t.Fatal(err)
			}
			if finished.Status != "failed" || finished.ErrorCode != "validation_failed" || failure.Code != "validation_failed" || !strings.Contains(failure.Message, "仅管理员可筛选 "+tc.field) {
				t.Fatalf("聊天运行时应保留 %s 的字段错误，实际状态 %s，错误码 %s，输出 %s", tc.field, finished.Status, finished.ErrorCode, finished.Output)
			}
		})
	}
}
