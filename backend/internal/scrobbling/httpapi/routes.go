package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/egress"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/scrobbling"
)

func Register(mux *http.ServeMux, guard *identity.Guard, s *scrobbling.Service) {
	const member = "/api/v1/me/scrobbling"
	const keys = "/api/v1/admin/scrobbling/lastfm-key"
	route := func(method, path, action string, body bool) {
		mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || (site == "same-site" && r.Header.Get("Origin") == "") {
				httpserver.WriteError(w, r, 403, "origin_forbidden", i18n.T("请求来源不受信任。", "The request comes from an untrusted origin."))
				return
			}
			if (method != "GET" || r.Header.Get("Origin") != "") && !guard.RequireSameOrigin(w, r) {
				return
			}
			var u identity.User
			if path == keys {
				var ok bool
				u, ok = guard.RequireAdmin(w, r)
				if !ok {
					return
				}
			} else {
				var err error
				u, err = guard.Authenticate(r)
				if err != nil {
					guard.WriteUnauthenticated(w, r)
					return
				}
			}
			key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
			if method != "GET" && (key == "" || len(key) > 256) {
				writeError(w, r, scrobbling.ErrInvalid)
				return
			}
			ctx := r.Context()
			if action == "authorize" {
				address, err := s.Authorize(ctx, u.ID, r.Header.Get("Origin"))
				if err != nil {
					writeError(w, r, err)
					return
				}
				httpserver.WriteJSON(w, 200, map[string]string{"url": address})
				return
			}
			if method != "GET" {
				c := scrobbling.Change{Action: action}
				if body && !httpserver.DecodeJSON(w, r, &c) {
					return
				}
				if action == "disconnect" {
					c.Action += "." + r.PathValue("service")
				}
				result, err := s.ApplyWithResponse(ctx, u.ID, u.Role, key, c)
				if err != nil {
					writeError(w, r, err)
					return
				}
				httpserver.WriteJSON(w, result.Status, result.Body)
				return
			}
			var out any
			var err error
			if path == keys {
				out, err = s.Keys(ctx)
			} else {
				out, err = s.Status(ctx, u.ID)
			}
			if err != nil {
				writeError(w, r, err)
				return
			}
			httpserver.WriteJSON(w, 200, out)
		})
	}
	route("GET", member, "", false)
	route("POST", member+"/lastfm/authorize", "authorize", false)
	route("POST", member+"/lastfm/complete", "complete", true)
	route("PUT", member+"/listenbrainz", "connect", true)
	route("PUT", member+"/listenbrainz/settings", "settings", true)
	route("DELETE", member+"/{service}", "disconnect", false)
	route("GET", keys, "", false)
	route("PUT", keys, "set_key", true)
	route("DELETE", keys, "clear_key", false)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, scrobbling.ErrInvalid):
		httpserver.WriteError(w, r, 400, "invalid_input", i18n.T("听歌同步参数无效。", "The scrobbling settings are invalid."))
	case errors.Is(err, scrobbling.ErrState):
		httpserver.WriteError(w, r, 400, "invalid_state", i18n.T("授权已过期或无效。请重新连接。", "The authorization has expired or is invalid. Reconnect to continue."))
	case errors.Is(err, scrobbling.ErrCredential):
		httpserver.WriteError(w, r, 400, "invalid_credential", i18n.T("听歌同步服务拒绝了登录凭据。", "The scrobbling service rejected your credentials."))
	case errors.Is(err, egress.ErrDenied):
		httpserver.WriteError(w, r, 403, "address_not_allowed", i18n.T("此服务地址未获准访问。", "Access to this service address is not allowed."))
	case errors.Is(err, scrobbling.ErrMissing):
		httpserver.WriteError(w, r, 409, "lastfm_unavailable", i18n.T("请先由管理员设置 Last.fm 应用密钥。", "Ask an administrator to set up the Last.fm application key first."))
	case errors.Is(err, scrobbling.ErrDisconnected):
		httpserver.WriteError(w, r, 409, "not_connected", i18n.T("请先连接 ListenBrainz。", "Connect to ListenBrainz first."))
	case errors.Is(err, scrobbling.ErrConflict):
		httpserver.WriteError(w, r, 409, "idempotency_conflict", i18n.T("此请求标识已用于其他操作。", "This request ID has already been used for another operation."))
	default:
		httpserver.WriteError(w, r, 503, "scrobbling_unavailable", i18n.T("听歌同步暂不可用。", "Scrobbling is temporarily unavailable."))
	}
}
