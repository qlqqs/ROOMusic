package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/httpserver"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLTracksAPIAuthenticationValidationAndRouting(t *testing.T) {
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "roomusic_tracks_http_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	id, token := uuid.New(), identity.GenerateSessionToken()
	if _, err := db.Exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1::uuid,'member','test','user')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2::uuid,now()+interval '1 hour')`, identity.HashSessionToken(token), id); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	New(db, identity.NewGuard(db, false, ""), t.TempDir(), nil).Register(mux)
	request := func(path string, loggedIn bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if loggedIn {
			r.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	for _, tc := range []struct {
		path string
		code string
	}{
		{"/api/v1/tracks?page=0", "invalid_pagination"},
		{"/api/v1/tracks?q=%00", "invalid_query"},
		{"/api/v1/tracks?sort=title&sort=artist", "invalid_sort"},
		{"/api/v1/tracks/queue?order=unknown", "invalid_queue_order"},
		{"/api/v1/tracks/queue?order=random&seed=not-a-uuid", "invalid_seed"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			if w := request(tc.path, false); w.Code != http.StatusUnauthorized {
				t.Errorf("未认证时应先返回 401，实际 %d %s", w.Code, w.Body.String())
			}
			w := request(tc.path, true)
			var payload httpserver.APIError
			err := json.Unmarshal(w.Body.Bytes(), &payload)
			if w.Code != http.StatusBadRequest || err != nil || payload.Error.Code != tc.code {
				t.Errorf("认证后应返回 400 %s，实际 %d %s，解码错误 %v", tc.code, w.Code, w.Body.String(), err)
			}
		})
	}

	w := request("/api/v1/tracks/queue", true)
	var queue catalog.LibraryQueue
	err = json.Unmarshal(w.Body.Bytes(), &queue)
	if w.Code != http.StatusOK || err != nil || queue.Order != "list" || queue.Limit != 10000 ||
		queue.Items == nil || len(queue.Items) != 0 || queue.Total != 0 || queue.Returned != 0 || queue.Seed != nil || queue.Truncated ||
		w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("空库队列响应错误，实际 %d %s %v，解码错误 %v", w.Code, w.Body.String(), w.Header(), err)
	}
}
