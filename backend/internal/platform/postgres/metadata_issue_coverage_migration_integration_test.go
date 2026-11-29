package postgres

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLMetadataIssueCoverageMigrationRoundTrip(t *testing.T) {
	const (
		oldVersion   = 137
		version      = 139
		legacy       = "e1130000-0000-4000-8000-000000000002"
		unidentified = "e1130000-0000-4000-8000-000000000003"
		shelved      = "e1130000-0000-4000-8000-000000000004"
		track        = "c1160000-0000-4000-8000-000000000003"
	)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, migrationPrefix(available, oldVersion))
	rollbackExec(t, db, correctionRollbackSeed+roleCreditRollbackSeed+modelCorrectionFieldsRollbackScope)
	rollbackExec(t, db, correctionOperationSQL, "release_issue_review")
	rollbackExec(t, db, `INSERT INTO releases(id,group_id,title,artist)
		SELECT new_releases.id,group_id,title,artist FROM releases CROSS JOIN unnest(ARRAY['e1130000-0000-4000-8000-000000000003'::uuid,
			'e1130000-0000-4000-8000-000000000004'::uuid]) new_releases(id)`)
	rollbackExec(t, db, `UPDATE curation_settings SET model='synthetic-model' WHERE id=1;
		UPDATE curation_correction_values SET display_field='artist',unverified=true,
			review_basis='[{"reason":"quote_not_found","value":"合成甲 / 合成乙","accepted":false}]';
		INSERT INTO curation_correction_scopes(directory_key,release_ids,source_digest,status)
		VALUES ('unidentified-fixture',ARRAY['e1130000-0000-4000-8000-000000000003'::uuid],'fixture-u','done'),
		       ('shelved-fixture',ARRAY['e1130000-0000-4000-8000-000000000004'::uuid],'fixture-s','shelved');
		INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,result)
		SELECT 'release',id,1,'fixture',status,result::jsonb FROM (VALUES
			('e1130000-0000-4000-8000-000000000002'::uuid,'unmatched','{}'),
			('e1130000-0000-4000-8000-000000000003'::uuid,'done','{"mode":"album","method":"","conflicts":["insufficient_evidence"]}'),
			('e1130000-0000-4000-8000-000000000004'::uuid,'unmatched','{}')
		) work(id,status,result);
		INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs,reason)
		SELECT id,'same_dir_split','organizer_v2','["fixture/01.flac","fixture/02.flac"]','same_directory_conflict' FROM releases`)

	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := governance.RefreshFieldLayers(t.Context(), tx, []string{legacy, unidentified, shelved}); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	const seedReview = `INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id)
		SELECT r.release_id,r.issue,r.basis,o.id FROM catalog_attention_reviews r
		JOIN operations o ON o.target_id=r.release_id AND o.operation_type='release_issue_review'
		WHERE r.release_id=$1 AND r.issue=$2`
	rollbackExec(t, db, seedReview, legacy, "grouping")
	check := func(phase, id string, ready bool, want ...string) {
		t.Helper()
		var actualReady bool
		var raw []byte
		err := db.QueryRowContext(t.Context(), `SELECT ready,to_json(ARRAY(SELECT issue||':'||reviewed::text
			FROM catalog_attention_reviews WHERE release_id=$1 ORDER BY issue)) FROM catalog_attention_release_state WHERE release_id=$1`,
			id).Scan(&actualReady, &raw)
		if err != nil {
			t.Fatal(err)
		}
		var issues []string
		err = json.Unmarshal(raw, &issues)
		if err != nil || actualReady != ready || !slices.Equal(issues, want) {
			t.Fatalf("%s %s 就绪=%t，问题=%v，期望 %t / %v，查询错误 %v", phase, id, actualReady, issues, ready, want, err)
		}
	}
	checkLegacy := func(phase string) {
		t.Helper()
		check(phase, legacy, true, "grouping:true", "model_unverified:"+track+":artist:false")
	}
	checkLegacy("0137")
	check("0137", unidentified, false)
	check("0137", shelved, false)

	upgraded := migrationPrefix(available, version)
	rollbackApply(t, db, upgraded)
	checkLegacy("0139")
	check("0139", unidentified, true, "grouping:false", "unidentified:false")
	check("0139", shelved, true, "correction_shelved:false", "grouping:false")
	// 两个新键通过约束，且视图能把它们的依据和核对行对上。
	rollbackExec(t, db, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		expected_revision,result_revision,before_state,after_state,response,request_id)
		SELECT gen_random_uuid(),actor_id,operation_type,target_type,r.id,gen_random_uuid(),fingerprint,
			expected_revision,result_revision,before_state,after_state,response,request_id
		FROM operations CROSS JOIN releases r WHERE operation_type='release_issue_review' AND r.id IN ($1,$2)`, unidentified, shelved)
	rollbackExec(t, db, seedReview, unidentified, "unidentified")
	rollbackExec(t, db, seedReview, shelved, "correction_shelved")
	check("核对后", unidentified, true, "grouping:false", "unidentified:true")
	check("核对后", shelved, true, "correction_shelved:true", "grouping:false")

	rollbackApply(t, db, migrationPrefix(available, version-1))
	const phase = "0138"
	checkLegacy(phase)
	check(phase, unidentified, false)
	check(phase, shelved, false)
	var reviews, operations int
	err = db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM release_issue_reviews),
		(SELECT count(*) FROM operations WHERE operation_type='release_issue_review')`).Scan(&reviews, &operations)
	if err != nil || reviews != 1 || operations != 3 {
		t.Fatalf("降级应清理新核对并保留旧核对与操作记录：核对 %d，操作 %d，错误 %v", reviews, operations, err)
	}
	for _, kind := range []string{"unidentified", "correction_shelved"} {
		assertCorrectionMigrationConstraint(t, db, `INSERT INTO catalog_attention_items(release_id,kind,field,basis)
			VALUES($1,$2,$2,'{}')`, "23514", legacy, kind)
		assertCorrectionMigrationConstraint(t, db, `INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id)
			SELECT $1,$2,'{}',id FROM operations WHERE operation_type='release_issue_review' AND target_id=$1`, "23514", legacy, kind)
	}
	rollbackApply(t, db, upgraded)
	checkLegacy("再次升级")
	check("再次升级", unidentified, true, "grouping:false", "unidentified:false")
	check("再次升级", shelved, true, "correction_shelved:false", "grouping:false")
}
