package app

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPostgreSQLSubsonicAPIKeyLifecycle(t *testing.T) {
	logger, logs := jsonLogger()
	a := newIntegrationTestApplicationWithLogger(t, logger)
	admin := setupSubsonicAdmin(t, a)
	const (
		username   = "subsonic-key-owner"
		otherName  = "subsonic-key-other"
		path       = subsonicMePath + "/api-keys"
		invalidKey = "subsonic-never-issued-key"
	)
	ownerID := createSubsonicMember(t, a, &admin, username)
	owner := loginPasswordUser(t, a, username, subsonicPassword, "user")
	createSubsonicMember(t, a, &admin, otherName)
	other := loginPasswordUser(t, a, otherName, subsonicPassword, "user")

	secrets := []string{invalidKey}
	requireNoSecret := func(t *testing.T, label, data string) {
		t.Helper()
		for _, secret := range secrets {
			if strings.Contains(data, secret) {
				t.Fatalf("%s 泄露了 API 密钥", label)
			}
		}
	}
	checkResponse := func(t *testing.T, label string, response *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		t.Helper()
		requireNoSecret(t, label+"响应头", fmt.Sprint(response.Header()))
		requireNoSecret(t, label+"响应体", response.Body.String())
		return response
	}
	type keyDetails struct {
		ID         string     `json:"id"`
		Name       string     `json:"name"`
		CreatedAt  time.Time  `json:"created_at"`
		LastUsedAt *time.Time `json:"last_used_at"`
	}
	type issuedKey struct {
		keyDetails
		Secret string `json:"secret"`
	}
	create := func(name string) issuedKey {
		t.Helper()
		response := a.request(t, http.MethodPost, path, map[string]string{"name": name}, &owner, nil)
		var result issuedKey
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal("创建 API 密钥响应无法解析")
		}
		if response.Code != http.StatusCreated || result.ID == "" || result.Name != name ||
			result.CreatedAt.IsZero() || result.LastUsedAt != nil || result.Secret == "" {
			t.Fatalf("创建 API 密钥 %q 没有返回预期的元数据和明文，HTTP %d", name, response.Code)
		}
		for _, secret := range secrets {
			if secret == result.Secret {
				t.Fatal("生成的 API 密钥重复")
			}
		}
		secrets = append(secrets, result.Secret)
		requireNoSecret(t, "创建密钥响应头", fmt.Sprint(response.Header()))
		return result
	}
	list := func(user *integrationTestUser) map[string]keyDetails {
		t.Helper()
		response := checkResponse(t, "密钥列表", a.request(t, http.MethodGet, path, nil, user, nil))
		payload := zonesSampleDecode[struct {
			Items []json.RawMessage `json:"items"`
		}](t, response, http.StatusOK)
		if payload.Items == nil {
			t.Fatal("密钥列表未返回 items 数组")
		}
		result := make(map[string]keyDetails, len(payload.Items))
		for _, raw := range payload.Items {
			var fields map[string]json.RawMessage
			var item keyDetails
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &item); err != nil {
				t.Fatal(err)
			}
			if len(fields) != 4 || fields["last_used_at"] == nil || item.ID == "" || item.Name == "" || item.CreatedAt.IsZero() {
				t.Fatalf("密钥列表项字段不符：%s", raw)
			}
			if _, duplicate := result[item.ID]; duplicate {
				t.Fatalf("密钥列表重复返回 %s", item.ID)
			}
			result[item.ID] = item
		}
		return result
	}

	if got := list(&owner); len(got) != 0 {
		t.Fatalf("新成员的密钥列表有 %d 项，期望 0", len(got))
	}
	first, second := create("Phone"), create("Desktop")
	items := list(&owner)
	if len(items) != 2 {
		t.Fatalf("成员的密钥列表有 %d 项，期望 2", len(items))
	}
	for _, key := range []issuedKey{first, second} {
		got := items[key.ID]
		if got.Name != key.Name || !got.CreatedAt.Equal(key.CreatedAt) || got.LastUsedAt != nil {
			t.Fatalf("密钥列表中 %q 的元数据不符：%+v", key.Name, got)
		}
	}
	if got := list(&other); len(got) != 0 {
		t.Fatalf("其他成员能看到 %d 把不属于自己的密钥", len(got))
	}
	revealPath := path + "/" + first.ID + "/secret"
	revealed := a.request(t, http.MethodGet, revealPath, nil, &owner, nil)
	requireNoSecret(t, "取回密钥响应头", fmt.Sprint(revealed.Header()))
	var reveal map[string]string
	if err := json.Unmarshal(revealed.Body.Bytes(), &reveal); err != nil ||
		revealed.Code != http.StatusOK || len(reveal) != 1 || reveal["secret"] != first.Secret {
		t.Fatalf("本人取回的密钥与生成结果不符，HTTP %d", revealed.Code)
	}
	requireAPIError(t, checkResponse(t, "他人取回", a.request(t, http.MethodGet, revealPath, nil, &other, nil)), http.StatusNotFound, "not_found")
	requireAPIError(t, checkResponse(t, "他人吊销", a.request(t, http.MethodDelete, path+"/"+first.ID, nil, &other, nil)), http.StatusNotFound, "not_found")

	requestIDs := map[string]bool{}
	keyRequest := func(t *testing.T, method, endpoint, value string, extra url.Values) *httptest.ResponseRecorder {
		t.Helper()
		params := url.Values{"apiKey": {value}, "c": {"key-client"}, "v": {"1.16.1"}, "f": {"json"}}
		for name, values := range extra {
			params[name] = values
		}
		response := checkResponse(t, endpoint, requestSubsonic(a, method, endpoint, params))
		id := response.Header().Get("X-Request-ID")
		if id == "" || requestIDs[id] {
			t.Fatal("密钥请求缺少唯一的 X-Request-ID")
		}
		requestIDs[id] = true
		return response
	}
	readLastUsed := func(id string) (sql.NullTime, string) {
		t.Helper()
		var used sql.NullTime
		var rowVersion string
		err := a.database.QueryRow(`SELECT last_used_at,xmin::text FROM subsonic_api_keys WHERE id=$1`, id).Scan(&used, &rowVersion)
		if err != nil {
			t.Fatal(err)
		}
		return used, rowVersion
	}
	user := subsonicBrowseJSON[map[string]any](t, keyRequest(t, http.MethodGet, "getUser", first.Secret, url.Values{"username": {username}}), "user")
	if user["username"] != username || user["adminRole"] != false {
		t.Fatalf("密钥没有认证为所属普通成员：%v", user)
	}
	used, rowVersion := readLastUsed(first.ID)
	listed := list(&owner)[first.ID].LastUsedAt
	if !used.Valid || used.Time.Before(first.CreatedAt) || listed == nil || !listed.Equal(used.Time) {
		t.Fatalf("首次密钥登录后 last_used_at 不符：数据库 %v，列表 %v", used, listed)
	}
	requireSubsonicOK(t, keyRequest(t, http.MethodPost, "ping", first.Secret, nil))
	if again, version := readLastUsed(first.ID); !again.Valid || !again.Time.Equal(used.Time) || version != rowVersion {
		t.Fatal("一分钟内重复登录改写了密钥行或 last_used_at")
	}
	mustExec(t, a, `UPDATE subsonic_api_keys SET last_used_at=now()-interval '2 minutes' WHERE id=$1`, first.ID)
	aged, _ := readLastUsed(first.ID)
	requireSubsonicOK(t, keyRequest(t, http.MethodGet, "ping", first.Secret, nil))
	if refreshed, _ := readLastUsed(first.ID); !refreshed.Valid || !refreshed.Time.After(aged.Time) {
		t.Fatal("超过一分钟后重新登录没有刷新 last_used_at")
	}

	requireSubsonicFailure(t, keyRequest(t, http.MethodGet, "ping", invalidKey, nil), http.StatusOK, 44)
	for _, field := range []string{"u", "p", "t", "s"} {
		t.Run("mixed-auth/"+field, func(t *testing.T) {
			for _, method := range []string{http.MethodGet, http.MethodPost} {
				requireSubsonicFailure(t, keyRequest(t, method, "ping", first.Secret, url.Values{field: {"sample"}}), http.StatusOK, 43)
			}
		})
	}
	for _, mode := range []string{"plain", "token", "plain-with-token"} {
		t.Run("legacy-auth/"+mode, func(t *testing.T) {
			params := subsonicParameters(username, subsonicPassword, mode)
			if mode == "plain-with-token" {
				params = subsonicParameters(username, subsonicPassword, "token")
				params.Set("p", subsonicPassword)
			}
			requireSubsonicOK(t, checkResponse(t, "旧式认证", requestSubsonic(a, http.MethodGet, "ping", params)))
		})
	}

	deleted := checkResponse(t, "吊销密钥", a.request(t, http.MethodDelete, path+"/"+first.ID, nil, &owner, nil))
	if deleted.Code != http.StatusNoContent || deleted.Body.Len() != 0 {
		t.Fatalf("吊销密钥的响应不符，HTTP %d，正文长度 %d", deleted.Code, deleted.Body.Len())
	}
	requireSubsonicFailure(t, keyRequest(t, http.MethodGet, "ping", first.Secret, nil), http.StatusOK, 44)
	requireAPIError(t, checkResponse(t, "取回已吊销密钥", a.request(t, http.MethodGet, revealPath, nil, &owner, nil)), http.StatusNotFound, "not_found")
	if got := list(&owner); len(got) != 1 || got[second.ID].Name != second.Name {
		t.Fatalf("吊销一把密钥后列表不符：%+v", got)
	}
	requireSubsonicOK(t, keyRequest(t, http.MethodGet, "ping", second.Secret, nil))
	disabled := checkResponse(t, "停用成员", a.request(t, http.MethodPatch, "/api/v1/users/"+ownerID, map[string]bool{"disabled": true}, &admin, nil))
	if disabled.Code != http.StatusOK {
		t.Fatalf("停用密钥所属成员失败，HTTP %d", disabled.Code)
	}
	requireSubsonicFailure(t, keyRequest(t, http.MethodGet, "ping", second.Secret, nil), http.StatusOK, 44)

	export := checkResponse(t, "诊断导出", a.request(t, http.MethodGet, "/api/v1/admin/diagnostics", nil, &admin, nil))
	if export.Code != http.StatusOK {
		t.Fatalf("诊断导出返回 HTTP %d", export.Code)
	}
	requireNoSecret(t, "服务日志", logs.String())
	for _, event := range logEvents(t, logs, "http.request.completed") {
		if id, _ := event["request_id"].(string); event["route_template"] == "/rest/" {
			delete(requestIDs, id)
		}
	}
	if len(requestIDs) != 0 {
		t.Fatalf("服务日志缺少 %d 条 API 密钥请求的完成记录", len(requestIDs))
	}
}
