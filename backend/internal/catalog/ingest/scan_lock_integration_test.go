package ingest

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func scanLockMedium(t *testing.T, db *sql.DB, root, title string) (release, medium string) {
	t.Helper()
	group, release, medium := uuid.New(), uuid.New(), uuid.New()
	feedbackExec(t, db, "INSERT INTO release_groups(id) VALUES($1)", group)
	feedbackExec(t, db, "INSERT INTO releases(id,group_id,title,artist,source_root_id) VALUES($1,$2,$3,'Artist',$4)", release, group, title, root)
	feedbackExec(t, db, "INSERT INTO media(id,release_id,position) VALUES($1,$2,1)", medium, release)
	return release, medium
}

func TestPostgreSQLScanConfirmationSelectsAffectedAndObservedFiles(t *testing.T) {
	db := feedbackDB(t)
	root, otherRoot := feedbackRoot(t, db), feedbackRoot(t, db)
	scan := ConfirmationScan{ID: feedbackRun(t, db), RootIDs: []string{root}, Succeeded: true}
	type releaseCase struct {
		directory, root    string
		affected, observed bool
		wantSignature      bool
	}
	cases := []releaseCase{
		{"affected-only", root, true, false, true},
		{"observed-only", root, false, true, true},
		{"affected-and-observed", root, true, true, true},
		{"neither", root, false, false, false},
		{"observed-in-other-root", otherRoot, false, true, false},
	}
	releases := make([]string, len(cases))
	for i, tc := range cases {
		release, medium := scanLockMedium(t, db, tc.root, tc.directory)
		releases[i] = release
		if tc.affected {
			scan.AffectedReleases = append(scan.AffectedReleases, release)
		}
		feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_size,observed_at)
			SELECT gen_random_uuid(),$1,position,'Track','Artist',$2,$3::text||'/'||filename,size,
				CASE WHEN position=1 AND $4 THEN started_at ELSE started_at-interval '1 minute' END
			FROM scan_runs CROSS JOIN (VALUES (1,'a.flac',100),(2,'b.flac',200)) f(position,filename,size)
			WHERE id=$5`, medium, tc.root, tc.directory, tc.observed, scan.ID)
	}

	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := FinishScanConfirmation(t.Context(), tx, scan); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for i, tc := range cases {
		t.Run(tc.directory, func(t *testing.T) {
			if !tc.wantSignature {
				assertEvidenceRows(t, db, "SELECT (curation_member_signature IS NULL)::text FROM releases WHERE id=$1", "true", releases[i])
				return
			}
			// 选中发行后，签名必须包含本轮未观察到的第二个成员。
			assertEvidenceRows(t, db, `SELECT COALESCE((curation_member_signature=sha256(convert_to(jsonb_build_array(
				jsonb_build_array($2::uuid,$3::text,100),jsonb_build_array($2::uuid,$4::text,200))::text,'UTF8')))::text,'NULL')
				FROM releases WHERE id=$1`, "true", releases[i], tc.root, tc.directory+"/a.flac", tc.directory+"/b.flac")
		})
	}
}

func TestPostgreSQLScanMissingMixedRootScopeAcrossBatches(t *testing.T) {
	db := feedbackDB(t)
	whole, scoped := feedbackRoot(t, db), feedbackRoot(t, db)
	f := NewScanFeedback(feedbackRun(t, db))
	coverage, err := json.Marshal(map[string][]string{whole: nil, scoped: {"inside"}})
	if err != nil {
		t.Fatal(err)
	}
	type source struct {
		root string
		pos  int
	}
	expected := make(map[source]string, 600)
	for _, root := range []string{whole, scoped} {
		_, medium := scanLockMedium(t, db, root, "Mixed root")
		feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at)
			SELECT gen_random_uuid(),$1,n,'Track','Artist',$2,
				CASE n%20 WHEN 1 THEN 'inside/child' WHEN 2 THEN 'inside-sibling' ELSE 'inside' END||'/'||n||'.flac',
				CASE WHEN n%20=0 THEN started_at ELSE started_at-interval '1 minute' END
			FROM scan_runs CROSS JOIN generate_series(1,300) n WHERE id=$3`, medium, root, f.scanID)
		for position := 1; position <= 300; position++ {
			status := "missing"
			if position%20 == 0 || (root == scoped && (position%20 == 1 || position%20 == 2)) {
				status = "present"
			}
			expected[source{root, position}] = status
		}
	}

	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := MarkMissingInDirectories(t.Context(), tx, f.scanID, []string{whole, scoped}, coverage, f); err != nil {
		t.Fatal(err)
	}
	if f.Broken() {
		t.Fatal(f.Err())
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if got := feedbackSummary(t, db, f).Tracks.Missing; got != 540 {
		t.Errorf("缺失反馈为 %d 首，期望 540 首", got)
	}
	rows, err := db.QueryContext(t.Context(), "SELECT source_root_id::text,position,source_status FROM tracks")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var key source
		var status string
		if err := rows.Scan(&key.root, &key.pos, &status); err != nil {
			t.Fatal(err)
		}
		if want := expected[key]; want != status {
			t.Errorf("根 %s 第 %d 首状态为 %q，期望 %q", key.root, key.pos, status, want)
		}
		delete(expected, key)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(expected) != 0 {
		t.Errorf("缺少 %d 首曲目的对账结果", len(expected))
	}
}

func TestPostgreSQLScanMissingCleanupRequiresBoundReplacement(t *testing.T) {
	db := feedbackDB(t)
	root := feedbackRoot(t, db)
	f := NewScanFeedback(feedbackRun(t, db))
	_, liveMedium := scanLockMedium(t, db, root, "Live")
	feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_identity,observed_at)
		SELECT gen_random_uuid(),$1,position,'Track','Artist',$2,path,identity,started_at
		FROM scan_runs CROSS JOIN (VALUES (1,'Album/bound.flac','bound'),(2,'Album/unbound.flac',NULL)) f(position,path,identity)
		WHERE id=$3`, liveMedium, root, f.scanID)
	_, oldMedium := scanLockMedium(t, db, root, "Old")
	feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
		VALUES (gen_random_uuid(),$1,1,'Old bound','Artist',$2,'Album/bound.flac','missing',now()-interval '1 day'),
		       (gen_random_uuid(),$1,2,'Old unbound','Artist',$2,'Album/unbound.flac','missing',now()-interval '1 day')`, oldMedium, root)

	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := MarkMissingSourcesWithFeedback(t.Context(), tx, f.scanID, []string{root}, f); err != nil {
		t.Fatal(err)
	}
	if f.Broken() {
		t.Fatal(f.Err())
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	assertEvidenceRows(t, db, "SELECT count(*)::text FROM tracks WHERE medium_id=$1 AND source_status='present'", "2", liveMedium)
	assertEvidenceRows(t, db, "SELECT relative_path FROM tracks WHERE medium_id=$1 AND source_status='missing'", "Album/unbound.flac", oldMedium)
	assertEvidenceRows(t, db, "SELECT count(*)::text FROM tracks WHERE medium_id=$1", "1", oldMedium)
}

func TestPostgreSQLTouchHeldSourcesSkipsUpdateForUnheldRoot(t *testing.T) {
	db := feedbackDB(t)
	scan, otherScan := feedbackRun(t, db), feedbackRun(t, db)
	root, otherRoot := feedbackRoot(t, db), feedbackRoot(t, db)
	for _, pair := range [][2]string{{scan, otherRoot}, {otherScan, root}} {
		if err := HoldSource(t.Context(), db, pair[0], pair[1], HeldFile, "Album/01.flac"); err != nil {
			t.Fatal(err)
		}
	}
	// 即使 UPDATE 匹配零行，语句级触发器也会报错。
	feedbackExec(t, db, `CREATE FUNCTION reject_observed_at_update() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'unexpected observed_at update'; END $$;
		CREATE TRIGGER reject_observed_at_update BEFORE UPDATE OF observed_at ON tracks
		FOR EACH STATEMENT EXECUTE FUNCTION reject_observed_at_update()`)
	if count, err := TouchHeldSources(t.Context(), db, scan, root); err != nil || count != 0 {
		t.Fatalf("本轮该根无保留来源，期望 0 且不执行 UPDATE，实际 %d，错误 %v", count, err)
	}
}
