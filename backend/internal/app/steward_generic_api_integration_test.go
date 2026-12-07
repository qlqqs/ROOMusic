package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
)

func TestPostgreSQLStewardGenericAPIConfirmation(t *testing.T) {
	const path = "/api/v1/admin/synthetic"
	const target = path + "/fixture?mode=local"
	const toolName = "api_request"
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	guard := identity.NewGuardWithSameHost(app.database)
	var calls atomic.Int32
	app.app.mux.HandleFunc("POST "+path+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		user, ok := guard.RequireAdmin(w, r)
		if !ok {
			return
		}
		if user.ID != admin.id || r.PathValue("id") != "fixture" || r.URL.Query().Get("mode") != "local" {
			t.Errorf("确认后收到用户 %q、路径 %q，期望用户 %q、路径 %q", user.ID, r.URL.RequestURI(), admin.id, target)
		}
		if r.Header.Get("Idempotency-Key") == "" {
			t.Error("确认后的请求缺少幂等键")
		}
		var body struct{ Enabled bool }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !body.Enabled {
			t.Errorf("确认后的请求体为 %+v，错误 %v", body, err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"enabled":true}`)
	})
	f := newStewardAPIFixture(t, app, admin)
	conversation := f.conversation(t, "assistant")
	proposal := f.askTool(t, conversation, toolName, map[string]any{
		"method": "POST", "path": target, "body": map[string]bool{"enabled": true},
	})
	plan := f.plan(t, proposal, toolName)
	item := plan.Items[0]
	if item.Revertible || item.Target != "POST "+target || len(item.Params) != 1 ||
		item.Params[0].Label == "" || item.Params[0].Value != "{\n  \"enabled\": true\n}" {
		t.Errorf("方案卡未显示不可撤销操作的目标或格式化请求体：%+v", item)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("确认前已调用写入路由 %d 次", got)
	}
	requireStewardAPIStatus(t, f.confirm(t, conversation, plan, nil, nil), http.StatusOK)
	if got := calls.Load(); got != 1 {
		t.Fatalf("确认后调用写入路由 %d 次，期望一次", got)
	}
	output := stewardAPICallOutput(t, f.call(t, conversation, toolName))
	body, ok := output["body"].(map[string]any)
	if output["status"] != float64(http.StatusCreated) || !ok || body["enabled"] != true {
		t.Errorf("对话中的写入结果为 %v", output)
	}
}
