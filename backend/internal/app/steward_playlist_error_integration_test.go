package app

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
)

func TestPostgreSQLStewardDraftMissingIDsReachClients(t *testing.T) {
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	ids := []string{uuid.New(), uuid.New()}
	input := map[string]any{"title": "修订草稿", "track_ids": ids}
	check := func(t *testing.T, raw []byte) {
		t.Helper()
		var output struct{ Code, Message string }
		if err := json.Unmarshal(raw, &output); err != nil {
			t.Fatal(err)
		}
		if output.Code != "not_found" || !strings.Contains(output.Message, strings.Join(ids, "、")) {
			t.Fatalf("期望列出两个无效编号 %v，实际 %s", ids, raw)
		}
	}
	t.Run("chat", func(t *testing.T) {
		f := newStewardAPIFixture(t, app, admin)
		r := f.askTool(t, f.conversation(t, "assistant"), "draft_playlist", input)
		end := stewardAPIEvent(t, r, func(e runtime.Event) bool { return e.ToolFinished != nil }).ToolFinished
		check(t, end.Output)
	})
	t.Run("mcp", func(t *testing.T) {
		server := httptest.NewServer(app.handler)
		t.Cleanup(server.Close)
		store := token.NewStore(app.database, identity.NewGuardWithSameHost(app.database))
		s := stewardMCPSession(t, server, store, admin.id, token.ScopeRead)
		check(t, []byte(c9MCPCall(t, s, "draft_playlist", input, "not_found")))
	})
}
