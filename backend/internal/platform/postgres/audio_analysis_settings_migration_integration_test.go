package postgres

import (
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLAudioAnalysisSettingsMigration(t *testing.T) {
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	before, after := migrationPrefix(available, 181), migrationPrefix(available, 182)
	for _, tc := range []struct {
		name           string
		existingTracks bool
	}{
		{"fresh", false},
		{"existing-tracks", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := openMigrationTestDatabase(t)
			rollbackApply(t, db, before)
			if tc.existingTracks {
				rollbackExec(t, db, scanGroupingLegacyRows)
			}
			old := rollbackSnapshot(t, db)
			checkSettings := func() {
				t.Helper()
				var enabled, paused bool
				var workers sql.NullInt64
				err := db.QueryRow("SELECT sonic_enabled,sonic_paused,workers FROM audio_analysis_settings WHERE id=1").Scan(&enabled, &paused, &workers)
				if err != nil || enabled != tc.existingTracks || paused || workers.Valid {
					t.Fatalf("0182 默认设置 enabled=%t paused=%t workers=%+v err=%v，期望 enabled=%t paused=false workers=NULL",
						enabled, paused, workers, err, tc.existingTracks)
				}
			}
			rollbackApply(t, db, after)
			checkSettings()
			upgraded := rollbackSnapshot(t, db)
			rollbackExec(t, db, "UPDATE audio_analysis_settings SET sonic_enabled=true,sonic_paused=true,workers=16 WHERE id=1")
			rollbackApply(t, db, before)
			if diff := postgrestest.Diff(old, rollbackSnapshot(t, db)); len(diff) != 0 {
				t.Fatalf("0182 回退差异 = %v", diff)
			}
			rollbackApply(t, db, after)
			checkSettings()
			if diff := postgrestest.Diff(upgraded, rollbackSnapshot(t, db)); len(diff) != 0 {
				t.Fatalf("0182 再升级差异 = %v", diff)
			}
		})
	}
}
