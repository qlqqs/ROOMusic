package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLClaimCoverageClearingPairedSuppressions(t *testing.T) {
	for _, clearFirst := range []bool{true, false} {
		name := "迁移后清除使撤销冲突"
		if clearFirst {
			name = "清除与认领交错使预览过期"
		}
		t.Run(name, func(t *testing.T) {
			env := newClaimEnvironment(t)
			app := env.application
			artwork, artworkSource := uuid.New(), uuid.New()
			mustExec(t, app, `INSERT INTO curation_suppressions(id,target_type,target_id,subject,value_hash,value,operation_id,created_by)
			  SELECT v.id,'release',o.target_id,v.subject,v.subject,to_jsonb(v.subject),o.id,o.actor_id
			  FROM (VALUES($1::uuid,'artwork'),($2::uuid,'artwork_source')) v(id,subject)
			  CROSS JOIN operations o WHERE o.target_id=$3 AND o.operation_type='release_correction'`, artwork, artworkSource, env.a)
			revision, sourceRevision, token := env.previewToken(t)
			body := claimBody(revision, sourceRevision, env.a, token)
			clear := func() *httptest.ResponseRecorder {
				return app.request(t, http.MethodDelete, curationBase+"/suppressions/"+artworkSource, nil, &env.admin, nil)
			}
			if clearFirst {
				holder, err := app.database.BeginTx(t.Context(), nil)
				if err != nil {
					t.Fatal(err)
				}
				defer holder.Rollback()
				// 先挡住清除请求，然后让认领也到达标记行锁。
				if _, err := holder.Exec(`SELECT id FROM curation_suppressions WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE`, []string{artwork, artworkSource}); err != nil {
					t.Fatal(err)
				}
				cleared, claimed := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
				go func() { cleared <- clear() }()
				waitForClaimSuppressionQuery(t, env, "DELETE FROM curation_suppressions")
				go func() { claimed <- env.claim(t, &env.admin, env.b, uuid.New(), body) }()
				waitForClaimSuppressionQuery(t, env, "SELECT id FROM curation_suppressions WHERE id=ANY")
				if err := holder.Rollback(); err != nil {
					t.Fatal(err)
				}
				if response := <-cleared; response.Code != http.StatusNoContent {
					t.Fatalf("清除标记返回 %d %s", response.Code, response.Body)
				}
				requireAPIError(t, <-claimed, http.StatusConflict, "claim_changed")
			} else {
				response := env.claim(t, &env.admin, env.b, uuid.New(), body)
				if response.Code != http.StatusOK {
					t.Fatalf("认领返回 %d %s", response.Code, response.Body)
				}
				operation := decodeJSONMap(t, response)["operation_id"].(string)
				if response := clear(); response.Code != http.StatusNoContent {
					t.Fatalf("清除标记返回 %d %s", response.Code, response.Body)
				}
				before := env.state(t)
				response = app.request(t, http.MethodPost, revertPath(operation), nil, &env.admin, idempotencyHeader(uuid.New()))
				requireAPIError(t, response, http.StatusConflict, "revert_conflict")
				if after := env.state(t); before != after {
					t.Fatalf("撤销冲突前状态=%+v，冲突后=%+v", before, after)
				}
			}
			if n := countRows(t, app, `SELECT count(*) FROM curation_suppressions WHERE id=ANY($1::uuid[])`, []string{artwork, artworkSource}); n != 0 {
				t.Fatalf("成对清除后仍有 %d 条标记", n)
			}
		})
	}
}

func waitForClaimSuppressionQuery(t *testing.T, env *claimEnvironment, query string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		if err := env.application.database.QueryRow(`SELECT EXISTS(
			SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE $1)`,
			"%"+query+"%").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("没有观测到等锁的 %q 查询", query)
}
