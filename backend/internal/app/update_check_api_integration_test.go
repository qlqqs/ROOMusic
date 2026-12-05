package app

import (
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

func TestPostgreSQLUpdateCheckAPIRejectsInvalidRequests(t *testing.T) {
	const base = "/api/v1/admin/update-check"
	app := newIntegrationTestApplication(t)
	admin := app.createUser(t, "admin")
	member := app.createUser(t, "user")
	disable := map[string]bool{"enabled": false}
	for _, tc := range []struct {
		name, method string
		user         *integrationTestUser
		body         any
		headers      map[string]string
		status       int
		code         string
	}{
		{name: "未登录读取", method: http.MethodGet, status: 401, code: "unauthorized"},
		{name: "未登录写入", method: http.MethodPut, body: disable, status: 401, code: "unauthorized"},
		{name: "成员读取", method: http.MethodGet, user: &member, status: 403, code: "forbidden"},
		{name: "成员写入", method: http.MethodPut, user: &member, body: disable, status: 403, code: "forbidden"},
		{name: "管理员缺少 enabled", method: http.MethodPut, user: &admin, body: map[string]bool{}, status: 400, code: "invalid_input"},
		{name: "管理员跨源写入", method: http.MethodPut, user: &admin, body: disable, headers: map[string]string{"Origin": "http://untrusted.example"}, status: 403, code: "origin_forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireAPIError(t, app.request(t, tc.method, base, tc.body, tc.user, tc.headers), tc.status, tc.code)
		})
	}
	var enabled bool
	if err := app.database.QueryRowContext(t.Context(), `SELECT enabled FROM update_check WHERE id`).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if !enabled {
		t.Error("被拒绝的请求改写了数据库开关")
	}

	t.Run("部署强制关闭", func(t *testing.T) {
		forced := newConfiguredIntegrationTestApplication(t, nil, config.Server{UpdateCheckDisabled: true})
		forcedAdmin := forced.createUser(t, "admin")
		r := forced.request(t, http.MethodPut, base, map[string]bool{"enabled": true}, &forcedAdmin, nil)
		requireAPIError(t, r, 409, "update_check_forced_off")
	})
}
