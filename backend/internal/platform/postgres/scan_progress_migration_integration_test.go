package postgres

import (
	"testing"

	"github.com/qlqq/roomusic/backend/migrations"
)

func TestPostgreSQLScanProgressPrecisionMigration0202(t *testing.T) {
	db := openMigrationTestDatabase(t)
	available, err := loadMigrations(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	apply := func(version int64) {
		t.Helper()
		rollbackApply(t, db, migrationPrefix(available, version))
	}
	exec := func(query string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), query); err != nil {
			t.Fatal(err)
		}
	}
	check := func(query string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRowContext(t.Context(), query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("进度为 %d，期望 %d", got, want)
		}
	}
	apply(201)
	exec(`INSERT INTO scan_runs(id,status,started_at,finished_at,feedback_version,progress_bp)
 VALUES(gen_random_uuid(),'canceled',now(),now(),1,3512),
       (gen_random_uuid(),'succeeded',now(),now(),1,10000),
       (gen_random_uuid(),'failed',now(),now(),NULL,NULL)`)
	apply(202)
	check("SELECT progress_ppm FROM scan_runs WHERE status='canceled'", 351200)
	check("SELECT progress_ppm FROM scan_runs WHERE status='succeeded'", 1000000)
	check("SELECT count(*) FROM scan_runs WHERE progress_ppm IS NULL AND status='failed'", 1)
	exec("UPDATE scan_runs SET progress_ppm=351299 WHERE status='canceled'")
	apply(201)
	check("SELECT progress_bp FROM scan_runs WHERE status='canceled'", 3512)
	check("SELECT progress_bp FROM scan_runs WHERE status='succeeded'", 10000)
	apply(202)
	check("SELECT progress_ppm FROM scan_runs WHERE status='canceled'", 351200)
}
