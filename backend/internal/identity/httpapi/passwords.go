package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func (handlers *Handlers) changePassword(w http.ResponseWriter, r *http.Request) {
	if !handlers.guard.RequireSameOrigin(w, r) {
		return
	}
	user, err := handlers.guard.Authenticate(r)
	if err != nil {
		handlers.guard.WriteUnauthenticated(w, r)
		return
	}
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !httpserver.DecodeJSON(w, r, &input) {
		return
	}
	cookie, _ := r.Cookie(identity.SessionCookieName)
	sessionTokenHash := identity.HashSessionToken(cookie.Value)
	if user.Role == "admin" {
		err = identity.ChangeAdminOwnPassword(r.Context(), handlers.database, user.ID, sessionTokenHash, input.NewPassword, handlers.passwordChangeHooks())
	} else {
		err = identity.ChangeOwnPassword(r.Context(), handlers.database, handlers.throttle, user.ID, sessionTokenHash, input.CurrentPassword, input.NewPassword, handlers.passwordChangeHooks())
	}
	if err != nil {
		handlers.writePasswordError(w, r, err, i18n.T("无法修改密码。", "Couldn't change the password."))
		return
	}
	if handlers.sessionRevoked != nil {
		handlers.sessionRevoked(user.ID)
	}
	httpserver.WriteJSON(w, 200, map[string]bool{"password_changed": true})
}

func (handlers *Handlers) resetPassword(w http.ResponseWriter, r *http.Request) {
	if !handlers.guard.RequireSameOrigin(w, r) {
		return
	}
	actor, ok := handlers.guard.RequireAdmin(w, r)
	if !ok {
		return
	}
	id, ok := userIDFromPath(w, r)
	if !ok {
		return
	}
	if strings.EqualFold(id, actor.ID) {
		httpserver.WriteError(w, r, 403, "self_password_reset", i18n.T("请先输入当前密码。", "Enter your current password first."))
		return
	}
	var input struct {
		Password string `json:"password"`
	}
	if !httpserver.DecodeJSON(w, r, &input) {
		return
	}
	if _, err := identity.ResetPassword(r.Context(), handlers.database, id, input.Password, handlers.passwordChangeHooks()); err != nil {
		handlers.writePasswordError(w, r, err, i18n.T("无法重置密码。", "Couldn't reset the password."))
		return
	}
	if handlers.sessionRevoked != nil {
		handlers.sessionRevoked(strings.ToLower(id))
	}
	httpserver.WriteJSON(w, 200, map[string]bool{"password_reset": true})
}

func (handlers *Handlers) writePasswordError(w http.ResponseWriter, r *http.Request, err error, message i18n.Text) {
	var throttled *identity.ThrottledError
	var hashError *identity.PasswordHashError
	switch {
	case errors.As(err, &throttled):
		writeThrottledError(w, r, throttled, i18n.T("当前密码输入错误次数过多。请几分钟后重试。", "Too many incorrect attempts to enter the current password. Try again in a few minutes."))
	case errors.Is(err, identity.ErrInvalidPassword):
		httpserver.WriteError(w, r, 400, "invalid_input", identity.PasswordRuleText)
	case errors.Is(err, identity.ErrWrongCurrentPassword):
		httpserver.WriteError(w, r, 403, "current_password_incorrect", i18n.T("当前密码不正确。", "The current password is incorrect."))
	case errors.Is(err, identity.ErrSessionEnded):
		handlers.guard.WriteUnauthenticated(w, r)
	case errors.Is(err, identity.ErrUserNotFound):
		httpserver.WriteError(w, r, 404, "not_found", i18n.T("用户不存在。", "User not found."))
	case errors.As(err, &hashError):
		httpserver.WriteError(w, r, 500, "internal_error", message)
	default:
		httpserver.WriteError(w, r, 503, "database_unavailable", message)
	}
}

func (handlers *Handlers) passwordChangeHooks() identity.PasswordChangeHooks {
	return identity.PasswordChangeHooks{Observer: handlers.passwordObserver, Revokers: handlers.credentialRevokers}
}
