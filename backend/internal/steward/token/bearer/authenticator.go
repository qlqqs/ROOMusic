// Package bearer 为使用个人访问令牌的 HTTP 入口提供认证与来源限速。
package bearer

import (
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/token"
)

type Authenticator struct {
	guard    *identity.Guard
	tokens   *token.Store
	throttle *identity.SourceThrottle
	logger   *slog.Logger
}

func New(guard *identity.Guard, tokens *token.Store, throttle *identity.SourceThrottle, logger *slog.Logger) *Authenticator {
	return &Authenticator{guard: guard, tokens: tokens, throttle: throttle, logger: logger}
}

// Authenticate 校验来源和令牌，失败时写出响应，成功时关联请求日志的用户。
func (a *Authenticator) Authenticate(w http.ResponseWriter, r *http.Request) (token.Principal, bool) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.guard.RequireOriginIfPresent(w, r) {
		return token.Principal{}, false
	}
	source := identity.SourceOf(r.RemoteAddr)
	if err := a.throttle.Check(source); err != nil {
		a.writeThrottled(w, r, source, err)
		return token.Principal{}, false
	}
	scheme, plaintext, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || plaintext == "" {
		a.unauthenticated(w, r, source)
		return token.Principal{}, false
	}
	principal, err := a.tokens.Validate(r.Context(), plaintext)
	if errors.Is(err, token.ErrUnauthenticated) {
		a.unauthenticated(w, r, source)
		return token.Principal{}, false
	}
	if err != nil {
		a.WriteDatabaseUnavailable(w, r)
		return token.Principal{}, false
	}
	httpserver.SetActor(r, principal.User.ID)
	return principal, true
}

func (a *Authenticator) unauthenticated(w http.ResponseWriter, r *http.Request, source string) {
	if err := a.throttle.Failed(source); err != nil {
		a.writeThrottled(w, r, source, err)
		return
	}
	w.Header().Set("WWW-Authenticate", "Bearer")
	httpserver.WriteError(w, r, 401, "unauthorized", i18n.T("访问令牌无效。", "The access token is invalid."))
}

func (a *Authenticator) writeThrottled(w http.ResponseWriter, r *http.Request, source string, err error) {
	throttled := err.(*identity.ThrottledError)
	seconds := int(math.Ceil(throttled.RetryAfter.Seconds()))
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	if throttled.Started {
		a.logger.WarnContext(r.Context(), "访问令牌认证失败的来源已暂停", "event", "steward.token.auth.throttled",
			"message", "访问令牌认证失败的来源已暂停", "module", "steward", "request_id", r.Header.Get("X-Request-ID"),
			"source", source, "retry_after_seconds", seconds)
	}
	httpserver.WriteError(w, r, 429, "too_many_attempts", i18n.T("认证尝试过于频繁。请稍后重试。", "Too many authentication attempts. Try again later."))
}

func (a *Authenticator) WriteDatabaseUnavailable(w http.ResponseWriter, r *http.Request) {
	a.logger.ErrorContext(r.Context(), "访问令牌认证数据暂时不可用", "event", "steward.request.failed",
		"message", "访问令牌认证数据暂时不可用", "module", "steward", "request_id", r.Header.Get("X-Request-ID"),
		"error_code", "database_unavailable")
	httpserver.WriteError(w, r, 503, "database_unavailable", i18n.T("暂时无法验证访问令牌。", "Couldn't verify the access token right now."))
}
