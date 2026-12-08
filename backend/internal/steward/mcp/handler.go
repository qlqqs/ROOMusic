// Package mcp 将个人访问令牌和管家工具合同适配为无状态 MCP HTTP 服务。
package mcp

import (
	"context"
	"log/slog"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
	"github.com/qlqq/roomusic/backend/internal/steward/token/bearer"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// MemberSettings 提供本次请求的成员开关。
type MemberSettings interface {
	GetMembersEnabled(context.Context) (bool, error)
}

// Handler 在 SDK 之前执行认证、失败限速及来源检查。
type Handler struct {
	auth      *bearer.Authenticator
	settings  MemberSettings
	registry  *tool.Registry
	logger    *slog.Logger
	transport http.Handler
}

type principalKey struct{}

// New 构造独立于登录限速的 MCP 入口；工具注册表应在装配前完成登记。
func New(auth *bearer.Authenticator, settings MemberSettings, registry *tool.Registry, logger *slog.Logger) *Handler {
	h := &Handler{auth: auth, settings: settings, registry: registry, logger: logger}
	h.transport = sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		principal := r.Context().Value(principalKey{}).(token.Principal)
		return h.serverFor(r.Context(), principal, r.Header.Get("X-Request-ID"))
	}, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true, MaxRequestBodyBytes: 1 << 20})
	return h
}

// ServeHTTP 每个请求都重新校验令牌、当前用户及成员开关，Cookie 不参与认证。
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.auth.Authenticate(w, r)
	if !ok {
		return
	}
	if principal.Scope == token.ScopeUpload {
		httpserver.WriteError(w, r, http.StatusForbidden, "forbidden", i18n.T("此令牌只能用于上传音乐。", "This token can only be used to upload music."))
		return
	}
	if principal.User.Role != "admin" {
		enabled, err := h.settings.GetMembersEnabled(r.Context())
		if err != nil {
			h.auth.WriteDatabaseUnavailable(w, r)
			return
		}
		if !enabled {
			httpserver.WriteError(w, r, 403, "steward_disabled", i18n.T("管理员已停用成员的管家功能。", "The administrator has disabled the Steward for members."))
			return
		}
	}
	h.transport.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, principal)))
}
