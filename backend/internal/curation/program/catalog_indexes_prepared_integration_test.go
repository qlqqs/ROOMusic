package program

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestPostgreSQLCatalogIndexesCorrectionPreparedPlan(t *testing.T) {
	scoped := postgrestest.NewSchema(t, "roomusic_test_")
	f := newPendingRefreshFixtureAt(t, scoped+"&default_query_exec_mode=cache_statement")
	f.db.SetMaxOpenConns(1)
	release, _ := f.release(t, "测试发行", "合成艺人")
	f.exec(t, `INSERT INTO release_groups(id) SELECT md5('prepared-group-'||n)::uuid FROM generate_series(1,1200) n;
		INSERT INTO releases(id,group_id,title,artist)
		SELECT md5('prepared-release-'||n)::uuid,md5('prepared-group-'||n)::uuid,'合成发行','合成艺人' FROM generate_series(1,1200) n`)
	f.exec(t, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		SELECT id,$1,'model_correction','release',id,gen_random_uuid(),'test',1,2,'{}','{}','{}','test' FROM releases`, f.adminID)
	f.exec(t, `INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id)
		SELECT 'test','test',id,'album','原值','修正'||n,'[]',id FROM releases CROSS JOIN generate_series(1,20) n`)
	f.exec(t, `ANALYZE releases; ANALYZE curation_correction_values; ANALYZE operations`)
	for i := range 7 {
		raw, err := f.writer.FilteredCorrections(t.Context(), release, 1, 20, "inactive")
		requirePendingRefreshOK(t, err)
		var list struct {
			Items []struct {
				ReleaseID string `json:"release_id"`
				Fields    []json.RawMessage
			}
		}
		requirePendingRefreshOK(t, json.Unmarshal(raw, &list))
		if len(list.Items) != 1 || list.Items[0].ReleaseID != release || len(list.Items[0].Fields) != 20 {
			t.Fatalf("单发行列表第 %d 次返回 %s", i+1, raw)
		}
	}
	var name string
	var generic, custom int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT name,generic_plans,custom_plans FROM pg_prepared_statements
		WHERE NOT from_sql AND statement LIKE 'WITH visible AS (%correction_status AS (%'`).Scan(&name, &generic, &custom))
	if generic+custom != 7 {
		t.Fatalf("同一物理连接上的已准备语句执行次数为 %d（通用 %d，定制 %d）", generic+custom, generic, custom)
	}
	t.Logf("同一连接执行 7 次，通用计划 %d 次、定制计划 %d 次", generic, custom)
	statement := fmt.Sprintf("EXECUTE %s(1,20,false,'%s')", pgx.Identifier{name}.Sanitize(), release)
	for _, mode := range []string{"auto", "force_generic_plan"} {
		t.Run(mode, func(t *testing.T) {
			tx, err := f.db.BeginTx(t.Context(), nil)
			requirePendingRefreshOK(t, err)
			defer tx.Rollback()
			// auto 验证第八次的实际选择，同时单独验证固定通用计划。
			_, err = tx.ExecContext(t.Context(), "SET LOCAL plan_cache_mode="+mode)
			requirePendingRefreshOK(t, err)
			plan, err := readCatalogPlan(tx.QueryContext(t.Context(), explainCatalogIndex+statement))
			requirePendingRefreshOK(t, err)
			if !strings.Contains(plan, "correction_value_release") || strings.Contains(plan, "Seq Scan on curation_correction_values") {
				t.Errorf("单发行查询未保持按发行索引读取：\n%s", plan)
			}
		})
	}
}
