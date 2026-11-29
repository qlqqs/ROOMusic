package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLCorrectionVerifyVersionMigrationRoundTrip(t *testing.T) {
	const version = 133
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, version-1), migrationPrefix(available, version)
	db := openMigrationTestDatabase(t)
	rollbackApply(t, db, before)
	rollbackExec(t, db, correctionRollbackSeed)
	rollbackExec(t, db, roleCreditRollbackSeed)
	rollbackExec(t, db, modelCorrectionFieldsRollbackScope)
	rollbackExec(t, db, `
INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,display_field,before_value,value,sources,operation_id)
SELECT directory_key,source_digest,release_id,'album_type','album_types','Album','Live','[{"quote":"Live"}]',operation_id
FROM curation_correction_values WHERE field='artist';`)
	rollbackExec(t, db, `UPDATE curation_correction_scopes SET result='[{"field":"album_type","value":"Live","accepted":true}]',attempts=2`)

	assertState := func(step, wantAlbumTypes string, upgraded bool) {
		t.Helper()
		var intact, hasVersion, hasIndex, hasAlbumTypes, projected bool
		err := db.QueryRowContext(t.Context(), `SELECT
		 (SELECT status='done' AND attempts=2 AND operation_id IS NOT NULL
		   AND result='[{"field":"album_type","value":"Live","accepted":true}]' FROM curation_correction_scopes),
		 EXISTS(SELECT FROM pg_attribute WHERE attrelid='curation_correction_scopes'::regclass AND attname='verify_version' AND NOT attisdropped),
		 to_regclass('correction_scope_verify') IS NOT NULL,
		 EXISTS(SELECT FROM pg_attribute WHERE attrelid='curation_correction_values'::regclass AND attname='album_types' AND NOT attisdropped),
		 (SELECT value=$1::jsonb FROM catalog_layer_values WHERE field='album_types' AND layer='model')`, wantAlbumTypes).
			Scan(&intact, &hasVersion, &hasIndex, &hasAlbumTypes, &projected)
		if err != nil || !intact || hasVersion != upgraded || hasIndex != upgraded || hasAlbumTypes != upgraded || !projected {
			t.Fatalf("%s：范围保留=%t，版本列=%t，索引=%t，类型列=%t，类型投影符合 %s=%t，错误 %v",
				step, intact, hasVersion, hasIndex, hasAlbumTypes, wantAlbumTypes, projected, err)
		}
	}
	assertDefault := func(step string) {
		t.Helper()
		var got int
		if err := db.QueryRowContext(t.Context(), `SELECT verify_version FROM curation_correction_scopes`).Scan(&got); err != nil || got != 1 {
			t.Fatalf("%s：旧范围应从核对版本 1 开始，实际 %d，错误 %v", step, got, err)
		}
	}
	assertState("0132 升级前", `["Live"]`, false)
	rollbackApply(t, db, after)
	assertDefault("升级")
	assertState("升级", `["Live"]`, true)
	rollbackExec(t, db, `UPDATE curation_correction_scopes SET verify_version=2;
		UPDATE curation_correction_values SET album_types=ARRAY['Album','Live'] WHERE field='album_type'`)
	assertState("写入合并类型", `["Album","Live"]`, true)

	if err := applyMigrationsFromFS(t.Context(), db, before); err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			t.Fatalf("回退到 0132：%v，原因：%v，详细信息：%s", err, pgErr, pgErr.Detail)
		}
		t.Fatal(err)
	}
	assertState("回退到 0132", `["Live"]`, false)
	rollbackApply(t, db, after)
	assertDefault("再次升级")
	assertState("再次升级", `["Live"]`, true)
}
