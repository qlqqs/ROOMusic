package ingest

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// 只改观察时间的写入不改变目录内容：不推进读取修订号，不登记归组范围待重算；同一连接上随后的真实改动照常推进。
func TestPostgreSQLObservedTimeWritesKeepCatalogRevision(t *testing.T) {
	db := feedbackDB(t)
	// 只留一条连接，事务里的开关若漏到事务之外，后面的真实改动就不会推进。
	db.SetMaxOpenConns(1)
	root, scan := feedbackRoot(t, db), feedbackRun(t, db)
	_, medium := scanLockMedium(t, db, root, "Album")
	feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
		SELECT gen_random_uuid(),$1,n,'Track','Artist',$2,'Album/0'||n||'.flac',CASE n WHEN 4 THEN 'missing' ELSE 'present' END,now()-interval '1 day'
		FROM generate_series(1,4) n`, medium, root)
	var ids []string
	rows, err := db.QueryContext(t.Context(), `SELECT id::text FROM tracks ORDER BY position`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	feedbackExec(t, db, `DELETE FROM local_scope_dirty`)

	state := func() (revision, dirty string) {
		t.Helper()
		if err := db.QueryRowContext(t.Context(), `SELECT (SELECT revision::text FROM catalog_read_revisions WHERE domain='catalog'),
			(SELECT count(*)::text FROM local_scope_dirty)`).Scan(&revision, &dirty); err != nil {
			t.Fatal(err)
		}
		return revision, dirty
	}
	observed := func() string {
		t.Helper()
		var positions string
		if err := db.QueryRowContext(t.Context(), `SELECT coalesce(string_agg(position::text,',' ORDER BY position),'') FROM tracks
			WHERE observed_at>=(SELECT started_at FROM scan_runs WHERE id=$1)`, scan).Scan(&positions); err != nil {
			t.Fatal(err)
		}
		return positions
	}
	before, _ := state()

	if err := TouchTracks(t.Context(), db, []string{ids[0], ids[3]}); err != nil {
		t.Fatal(err)
	}
	if got := observed(); got != "1" {
		t.Errorf("未变候选写入观察时间的曲目 = %s，期望只有在场的第 1 首", got)
	}
	if err := HoldSource(t.Context(), db, scan, root, HeldFile, "Album/02.flac"); err != nil {
		t.Fatal(err)
	}
	media, err := TouchHeldSources(t.Context(), db, scan, root)
	if err != nil || !slices.Equal(media, []string{medium}) {
		t.Fatalf("保住来源所在的碟 = %v，错误 %v，期望 %s", media, err, medium)
	}
	if got := observed(); got != "1,2" {
		t.Errorf("保住来源后写入观察时间的曲目 = %s，期望 1,2", got)
	}
	if revision, dirty := state(); revision != before || dirty != "0" {
		t.Errorf("只改观察时间后修订号 %s、待重算范围 %s 行，期望仍为 %s、0 行", revision, dirty, before)
	}

	feedbackExec(t, db, `UPDATE tracks SET relative_path='Album/changed.flac' WHERE id=$1`, ids[2])
	if revision, dirty := state(); revision == before || dirty != "1" {
		t.Errorf("真实改动后修订号 %s、待重算范围 %s 行，期望修订号变化、1 行", revision, dirty)
	}
}

// 有目录范围时，消失曲目与借用指纹的来源都按目录索引查找，不读整根。
func TestPostgreSQLScopedScanUsesDirectoryIndex(t *testing.T) {
	db := feedbackDB(t)
	db.SetMaxOpenConns(1)
	root, scan := feedbackRoot(t, db), feedbackRun(t, db)
	_, medium := scanLockMedium(t, db, root, "Library")
	feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,content_fingerprint,observed_at)
		SELECT gen_random_uuid(),$1,n,'Track','Artist',$2,'Dir'||n/2||'/'||n||'.flac',md5(n::text),now() FROM generate_series(1,6000) n`, medium, root)
	feedbackExec(t, db, `ANALYZE tracks`)
	feedbackExec(t, db, `SET jit=off`)
	directories := []string{"Dir1", "Dir2", "Dir2", "None"}
	var plan strings.Builder
	rows, err := db.QueryContext(t.Context(), `EXPLAIN WITH `+vanishedTracksCTE(directories)+` SELECT id FROM vanished`, scan, root, directories)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "tracks_scan_directory_idx") || strings.Contains(plan.String(), "Seq Scan on tracks") {
		t.Errorf("局部范围没有走目录索引：\n%s", plan.String())
	}

	for _, scope := range []struct {
		name        string
		directories []string
		want        string
	}{{"两个目录", directories, "4"}, {"空范围", []string{}, "0"}, {"整根", nil, "6000"}} {
		t.Run(scope.name, func(t *testing.T) {
			assertEvidenceRows(t, db, `WITH `+vanishedTracksCTE(scope.directories)+` SELECT count(*)::text FROM vanished`, scope.want, scan, root, scope.directories)
		})
	}
}

// 缺失对账按有效观察时间判断：所在目录在本轮已被看到的曲目不转缺失；转为缺失的写回转换前的有效时间。
func TestPostgreSQLMissingReconciliationUsesDirectoryObservation(t *testing.T) {
	db := feedbackDB(t)
	root, scan := feedbackRoot(t, db), feedbackRun(t, db)
	_, medium := scanLockMedium(t, db, root, "Album")
	feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at)
		SELECT gen_random_uuid(),$1,n,'Track','Artist',$2,(ARRAY['Seen','Earlier','Never'])[n]||'/01.flac',s.started_at-interval '2 days'
		FROM generate_series(1,3) n CROSS JOIN scan_runs s WHERE s.id=$3`, medium, root, scan)
	feedbackExec(t, db, `INSERT INTO library_directory_states(root_id,directory,signature,versions_digest,scan_run_id,observed_at)
		SELECT $1,d.directory,repeat('a',64)||':'||repeat('b',64),'synthetic',s.id,s.started_at+d.age
		FROM scan_runs s CROSS JOIN (VALUES('Seen',interval '0'),('Earlier',interval '-1 day'),('Never',NULL)) d(directory,age) WHERE s.id=$2`, root, scan)
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := MarkMissingInDirectories(t.Context(), tx, scan, []string{root}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	assertEvidenceRows(t, db, `SELECT string_agg(relative_path||' '||source_status||' '||(extract(epoch FROM s.started_at-t.observed_at)/86400)::int,',' ORDER BY position)
		FROM tracks t CROSS JOIN scan_runs s WHERE s.id=$1`, "Seen/01.flac present 2,Earlier/01.flac missing 1,Never/01.flac missing 2", scan)
}
