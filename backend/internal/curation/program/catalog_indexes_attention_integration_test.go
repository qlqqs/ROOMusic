package program

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/migrations"
)

func applyCatalogIndexesSQL(t *testing.T, db *sql.DB, suffix string) {
	t.Helper()
	query, err := migrations.Files.ReadFile("0177_catalog_query_indexes" + suffix + ".sql")
	requirePendingRefreshOK(t, err)
	tx, err := db.BeginTx(t.Context(), nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	// 0189 给视图增加了 source_created_at 列，CREATE OR REPLACE VIEW 无法删除该列。
	execAttentionTestSQL(t, tx, "DROP VIEW track_effective")
	_, err = tx.ExecContext(t.Context(), string(query))
	requirePendingRefreshOK(t, err)
	requirePendingRefreshOK(t, tx.Commit())
}

type attentionTestDB interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func execAttentionTestSQL(t *testing.T, db attentionTestDB, query string) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query)
	requirePendingRefreshOK(t, err)
}

func installAttentionCallLog(t *testing.T, db attentionTestDB) {
	t.Helper()
	// 原函数保留 OID，所有调用入口均经过记录。临时表随保存点一起回滚。
	execAttentionTestSQL(t, db, `CREATE TEMP TABLE attention_calls(ids uuid[] NOT NULL);
		DO $$ DECLARE definition text; BEGIN
			SELECT pg_get_functiondef('catalog_refresh_attention(uuid[])'::regprocedure) INTO definition;
			EXECUTE replace(definition, 'catalog_refresh_attention(', 'test_refresh_attention(');
		END $$;
		CREATE OR REPLACE FUNCTION catalog_refresh_attention(ids uuid[]) RETURNS void LANGUAGE plpgsql AS $$
		BEGIN
			INSERT INTO attention_calls VALUES (ids);
			PERFORM test_refresh_attention(ids);
		END $$;`)
}

func attentionCallCount(t *testing.T, db attentionTestDB, wantCalls, wantIDs int) {
	t.Helper()
	var calls, ids int
	requirePendingRefreshOK(t, db.QueryRowContext(t.Context(), `SELECT count(*),coalesce(sum(cardinality(ids)),0) FROM attention_calls`).Scan(&calls, &ids))
	if calls != wantCalls || ids != wantIDs {
		t.Errorf("关注刷新调用 %d 次、传入 %d 个编号，预期 %d 次、%d 个编号", calls, ids, wantCalls, wantIDs)
	}
}

func attentionProjection(t *testing.T, db attentionTestDB) (string, int) {
	t.Helper()
	var digest string
	var n int
	requirePendingRefreshOK(t, db.QueryRowContext(t.Context(), `SELECT md5(coalesce(string_agg(x,E'\n' ORDER BY x),'')),count(*)
		FROM (SELECT (to_jsonb(a)-'detected_at')::text AS x FROM catalog_attention_items a) rows`).Scan(&digest, &n))
	return digest, n
}

func seedAttentionBatch(t *testing.T, f pendingRefreshFixture, n int) {
	t.Helper()
	f.exec(t, `CREATE FUNCTION test_batch_id(i int) RETURNS uuid LANGUAGE sql IMMUTABLE AS 'SELECT md5(i::text)::uuid'`)
	f.exec(t, `INSERT INTO release_groups(id) SELECT test_batch_id(i) FROM generate_series(1,$1) i`, n)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist)
		SELECT id,id,'合成发行','合成艺人' FROM (SELECT test_batch_id(i) id FROM generate_series(1,$1) i) ids`, n)
	f.exec(t, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		SELECT 'release',id,1,'test','pending' FROM releases`)
	f.exec(t, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id,candidates,reason)
		SELECT id,'title','"合成发行"','tag','medium','uncertain_apply','majority_v1','["合成发行","候选"]','inconsistent_candidates' FROM releases`)
}

func TestPostgreSQLCatalogIndexesAttentionStatements(t *testing.T) {
	f := newPendingRefreshFixture(t)
	f.db.SetMaxOpenConns(1)
	seedAttentionBatch(t, f, 1001)
	f.exec(t, `DELETE FROM curation_work_states WHERE target_id=test_batch_id(1001)`)
	update := `UPDATE curation_work_states SET status='matched' WHERE subject='release'`
	upsert := `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		VALUES ('release',test_batch_id(1),1,'test','conflict'),('release',test_batch_id(1001),1,'test','matched')
		ON CONFLICT (subject,target_id) DO UPDATE SET status=excluded.status`
	f.exec(t, `INSERT INTO curation_release_match_results(release_id,source,status) SELECT id,'musicbrainz','unmatched' FROM releases WHERE id IN (test_batch_id(2),test_batch_id(3),test_batch_id(4))`)
	cascade := `DELETE FROM releases WHERE id IN (test_batch_id(2),test_batch_id(3))`

	// 两轮从同一批行开始。回滚业务写入和包装函数后再切换迁移。
	var previous []string
	for _, version := range []string{"0176", "0177"} {
		if version == "0176" {
			applyCatalogIndexesSQL(t, f.db, ".down")
		} else {
			applyCatalogIndexesSQL(t, f.db, "")
		}
		tx, err := f.db.BeginTx(t.Context(), nil)
		requirePendingRefreshOK(t, err)
		defer tx.Rollback()
		installAttentionCallLog(t, tx)
		var got []string
		for _, step := range []struct {
			name, query string
			rows        int
		}{
			{"更新千行", update, 1000},
			{"混合插入和更新", upsert, 2},
			{"空转换表", `UPDATE curation_work_states SET status='matched' WHERE false`, 0},
			{"UPSERT 只更新", `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
				VALUES ('release',test_batch_id(1),1,'test','matched') ON CONFLICT(subject,target_id) DO UPDATE SET status=excluded.status`, 1},
			{"级联删除", cascade, 2},
			{"级联删除后更新对应", `UPDATE curation_release_match_results SET status='conflict'
				WHERE release_id=test_batch_id(4)`, 1},
		} {
			execAttentionTestSQL(t, tx, "TRUNCATE attention_calls")
			execAttentionTestSQL(t, tx, step.query)
			wantCalls := step.rows
			if version == "0177" && wantCalls > 0 {
				wantCalls = 1
			}
			t.Logf("%s %s", version, step.name)
			attentionCallCount(t, tx, wantCalls, step.rows)
			digest, rows := attentionProjection(t, tx)
			if rows == 0 {
				t.Fatal("关注项夹具没有产生投影")
			}
			got = append(got, digest)
		}
		if version == "0177" {
			execAttentionTestSQL(t, tx, "TRUNCATE attention_calls")
			execAttentionTestSQL(t, tx, "SAVEPOINT test_attention")
			execAttentionTestSQL(t, tx, `UPDATE curation_work_states SET status='pending' WHERE target_id=test_batch_id(1)`)
			attentionCallCount(t, tx, 1, 1)
			changed, _ := attentionProjection(t, tx)
			if changed == got[len(got)-1] {
				t.Error("保存点内的状态改动没有改变关注投影")
			}
			execAttentionTestSQL(t, tx, "ROLLBACK TO SAVEPOINT test_attention")
			attentionCallCount(t, tx, 0, 0)
			digest, _ := attentionProjection(t, tx)
			if digest != got[len(got)-1] {
				t.Error("回滚保存点后关注项仍有变化")
			}
			// 约束报错发生在 BEFORE 之后，AFTER 之前。回退保存点后还要能再刷新一次。
			_, err := tx.ExecContext(t.Context(), `UPDATE curation_work_states SET status='invalid' WHERE target_id=test_batch_id(1)`)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
				t.Fatalf("保存点内应由状态约束拒绝写入，实际 %v", err)
			}
			execAttentionTestSQL(t, tx, "ROLLBACK TO SAVEPOINT test_attention")
			attentionCallCount(t, tx, 0, 0)
			execAttentionTestSQL(t, tx, `UPDATE curation_work_states SET status='pending' WHERE target_id=test_batch_id(1)`)
			attentionCallCount(t, tx, 1, 1)
			for i := range got {
				if got[i] != previous[i] {
					t.Errorf("第 %d 步在 0176 与 0177 的关注项不同", i+1)
				}
			}
		}
		requirePendingRefreshOK(t, tx.Rollback())
		previous = got
	}
}

func TestPostgreSQLCatalogIndexesCorrectionRetryAll(t *testing.T) {
	f := newPendingRefreshFixture(t)
	f.db.SetMaxOpenConns(1)
	seedAttentionBatch(t, f, 6500)
	f.exec(t, `UPDATE curation_settings SET model='synthetic',enabled_by=$1 WHERE id=1`, f.adminID)
	f.exec(t, `INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status,attempts,last_error)
		SELECT 'scope-'||i,ARRAY[test_batch_id(i)],'synthetic',CASE WHEN i%2=0 THEN 'shelved' ELSE 'done' END,2,'synthetic'
		FROM generate_series(1,6500) i`)
	f.exec(t, `UPDATE curation_work_states SET status='matched'`)

	var baseline string
	for _, version := range []string{"0177", "0176"} {
		suffix := ""
		if version == "0176" {
			suffix = ".down"
		}
		if suffix != "" {
			applyCatalogIndexesSQL(t, f.db, suffix)
		}
		installAttentionCallLog(t, f.db)
		n, err := f.writer.RetryCorrections(t.Context(), f.adminID, uuid.New(), apicontract.CorrectionRetryAll)
		requirePendingRefreshOK(t, err)
		if n != 6500 {
			t.Errorf("%s 全部重试更新 %d 个范围，预期 6500", version, n)
		}
		// 0176 的逐行触发器直接拼接 OLD 和 NEW 成员，保留同一编号的两次出现。
		wantCalls, wantIDs := 6500, 13000
		if version == "0177" {
			wantCalls, wantIDs = 1, 6500
		}
		t.Logf("%s 全部重试的刷新次数应为 %d", version, wantCalls)
		attentionCallCount(t, f.db, wantCalls, wantIDs)
		digest, count := attentionProjection(t, f.db)
		if count == 0 {
			t.Error("全部重试后没有关注项，无法覆盖仍可展示的已完成范围")
		}
		if version == "0176" && digest != baseline {
			t.Error("全部重试后 0176 与 0177 的关注项不同")
		}
		baseline = digest
		if version == "0177" {
			f.exec(t, `UPDATE curation_correction_scopes SET status=CASE WHEN right(directory_key,1) IN ('0','2','4','6','8') THEN 'shelved' ELSE 'done' END,
				attempts=2,last_error='synthetic',redo_requested_at=NULL`)
			f.exec(t, "DROP TABLE attention_calls; DROP FUNCTION test_refresh_attention(uuid[])")
		}
	}
}
