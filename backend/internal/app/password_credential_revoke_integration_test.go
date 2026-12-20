package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/token"
)

// passwordCredentials 是一个账号在别的能力里保管的长期凭据：Subsonic API 密钥与管家访问令牌。
type passwordCredentials struct {
	apiKey, stewardToken string
}

func issuePasswordCredentials(t *testing.T, a *integrationTestApplication, user integrationTestUser) passwordCredentials {
	t.Helper()
	response := a.request(t, http.MethodPost, subsonicMePath+"/api-keys", map[string]string{"name": "合成客户端"}, &user, nil)
	var key struct {
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &key); err != nil || response.Code != http.StatusCreated || key.Secret == "" {
		t.Fatalf("创建 API 密钥：HTTP %d %s", response.Code, response.Body)
	}
	_, plaintext := issueUploadTestToken(t, a, user, token.ScopeRead, "合成只读令牌")
	return passwordCredentials{apiKey: key.Secret, stewardToken: plaintext}
}

func apiKeyPing(a *integrationTestApplication, key string) *httptest.ResponseRecorder {
	return requestSubsonic(a, http.MethodGet, "ping", url.Values{"apiKey": {key}, "c": {"key-client"}, "v": {"1.16.1"}, "f": {"json"}})
}

func stewardTokenRequest(t *testing.T, a *integrationTestApplication, plaintext string) *httptest.ResponseRecorder {
	t.Helper()
	return uploadRequestWithHeaders(t, a, http.MethodPost, "/api/v1/mcp", map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/list", "params": map[string]any{},
	}, map[string]string{
		"Authorization":        "Bearer " + plaintext,
		"Accept":               "application/json, text/event-stream",
		"MCP-Protocol-Version": "2025-11-25",
	})
}

func requirePasswordCredentialsValid(t *testing.T, a *integrationTestApplication, credentials passwordCredentials) {
	t.Helper()
	requireSubsonicOK(t, apiKeyPing(a, credentials.apiKey))
	if response := stewardTokenRequest(t, a, credentials.stewardToken); response.Code == http.StatusUnauthorized || response.Code == http.StatusTooManyRequests {
		t.Fatalf("管家令牌应仍有效：HTTP %d %s", response.Code, response.Body)
	}
}

func requirePasswordCredentialsRevoked(t *testing.T, a *integrationTestApplication, credentials passwordCredentials) {
	t.Helper()
	requireSubsonicFailure(t, apiKeyPing(a, credentials.apiKey), http.StatusOK, 44)
	requireUploadBearerChallenge(t, stewardTokenRequest(t, a, credentials.stewardToken))
}

// 改密与重置（本人改密、管理员改自己的密码、管理员重置他人）之后，旧 API 密钥和旧管家令牌立即认证失败，
// p 方式的缓存也不再放行旧密码；同一账号之后新建的凭据照常可用，别的账号不受影响。
func TestPostgreSQLPasswordChangeRevokesLongLivedCredentials(t *testing.T) {
	const next = "rotated-subsonic-password"
	for _, path := range []string{"member-own", "admin-own", "admin-reset"} {
		t.Run(path, func(t *testing.T) {
			a := newSubsonicTestApplication(t)
			admin := setupSubsonicAdmin(t, a)
			memberName := "credential-" + path
			createSubsonicMember(t, a, &admin, memberName)
			member := loginPasswordUser(t, a, memberName, subsonicPassword, "user")
			target, targetName, actor := member, memberName, &member
			bystander := admin
			switch path {
			case "admin-own":
				target, targetName, actor, bystander = admin, subsonicAdmin, &admin, member
			case "admin-reset":
				actor = &admin
			}
			credentials := issuePasswordCredentials(t, a, target)
			untouched := issuePasswordCredentials(t, a, bystander)
			requirePasswordCredentialsValid(t, a, credentials)
			// 预热 p 方式缓存：改密后缓存命中也不能再放行旧密码。
			requireSubsonicOK(t, requestSubsonic(a, http.MethodGet, "ping", subsonicParameters(targetName, subsonicPassword, "plain")))

			switch path {
			case "admin-reset":
				requirePasswordSuccess(t, a.request(t, http.MethodPost, "/api/v1/users/"+target.id+"/password", map[string]string{"password": next}, actor, nil), "password_reset")
			default:
				requirePasswordSuccess(t, a.request(t, http.MethodPost, "/api/v1/auth/password", ownPasswordBody(subsonicPassword, next), actor, nil), "password_changed")
			}

			requirePasswordCredentialsRevoked(t, a, credentials)
			requireSubsonicFailure(t, requestSubsonic(a, http.MethodGet, "ping", subsonicParameters(targetName, subsonicPassword, "plain")), http.StatusOK, 40)
			requireSubsonicOK(t, requestSubsonic(a, http.MethodGet, "ping", subsonicParameters(targetName, next, "plain")))
			requirePasswordCredentialsValid(t, a, untouched)
			if path == "admin-reset" {
				target = loginPasswordUser(t, a, targetName, next, "user")
			}
			requirePasswordCredentialsValid(t, a, issuePasswordCredentials(t, a, target))
		})
	}
}

// 撤销任一步出错时整个事务回滚：密码、会话、API 密钥和管家令牌都保持原样。
func TestPostgreSQLPasswordResetRevokeFailureRollsBack(t *testing.T) {
	for _, table := range []string{"subsonic_api_keys", "steward_access_tokens"} {
		t.Run(table, func(t *testing.T) {
			a := newSubsonicTestApplication(t)
			admin := setupSubsonicAdmin(t, a)
			const name = "credential-rollback"
			id := createSubsonicMember(t, a, &admin, name)
			member := loginPasswordUser(t, a, name, subsonicPassword, "user")
			credentials := issuePasswordCredentials(t, a, member)
			mustExec(t, a, `CREATE FUNCTION reject_credential_revoke() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'test credential revoke failure'; END
$$`)
			mustExec(t, a, `CREATE TRIGGER reject_credential_revoke BEFORE UPDATE OR DELETE ON `+table+` FOR EACH ROW EXECUTE FUNCTION reject_credential_revoke()`)
			var before string
			if err := a.database.QueryRow(`SELECT password_hash FROM users WHERE id=$1`, id).Scan(&before); err != nil {
				t.Fatal(err)
			}

			requireAPIError(t, a.request(t, http.MethodPost, "/api/v1/users/"+id+"/password", map[string]string{"password": "rejected-reset-password"}, &admin, nil), http.StatusServiceUnavailable, "database_unavailable")

			var after string
			if err := a.database.QueryRow(`SELECT password_hash FROM users WHERE id=$1`, id).Scan(&after); err != nil || after != before {
				t.Fatalf("撤销失败后密码被修改：%v", err)
			}
			requirePasswordSession(t, a, &member, http.StatusOK)
			mustExec(t, a, `DROP TRIGGER reject_credential_revoke ON `+table)
			requirePasswordCredentialsValid(t, a, credentials)
			requireSubsonicOK(t, requestSubsonic(a, http.MethodGet, "ping", subsonicParameters(name, subsonicPassword, "plain")))
		})
	}
}

// 停用账号的行为不变：停用期间凭据认证失败，恢复后原有密钥与令牌照常可用（停用不删除凭据）。
func TestPostgreSQLDisabledAccountKeepsLongLivedCredentials(t *testing.T) {
	a := newSubsonicTestApplication(t)
	admin := setupSubsonicAdmin(t, a)
	const name = "credential-disabled"
	id := createSubsonicMember(t, a, &admin, name)
	member := loginPasswordUser(t, a, name, subsonicPassword, "user")
	credentials := issuePasswordCredentials(t, a, member)
	setDisabled := func(disabled bool) {
		t.Helper()
		if response := a.request(t, http.MethodPatch, "/api/v1/users/"+id, map[string]bool{"disabled": disabled}, &admin, nil); response.Code != http.StatusOK {
			t.Fatalf("设置停用=%v：HTTP %d %s", disabled, response.Code, response.Body)
		}
	}
	setDisabled(true)
	requirePasswordCredentialsRevoked(t, a, credentials)
	setDisabled(false)
	requirePasswordCredentialsValid(t, a, credentials)
}
