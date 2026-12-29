package ingest

import (
	"database/sql"
	"fmt"
	"testing"
)

// classifiedRows 按原 CASE 条件从扫描记录逐行算出六个计数。
func classifiedRows(t *testing.T, db *sql.DB, scanID string) ScanChangeSummary {
	t.Helper()
	const class = `CASE WHEN NOT existed_before THEN 'added' WHEN present_before AND NOT present_after THEN 'missing' ELSE 'updated' END`
	feedbackCount(t, db, `SELECT count(*) FROM scan_catalog_changes WHERE scan_run_id=$1 AND classification IS DISTINCT FROM `+class, 0, scanID)
	var s ScanChangeSummary
	if err := db.QueryRowContext(t.Context(), `SELECT count(*) FILTER (WHERE entity_kind='album' AND class='added'),
		count(*) FILTER (WHERE entity_kind='album' AND class='updated'),count(*) FILTER (WHERE entity_kind='album' AND class='missing'),
		count(*) FILTER (WHERE entity_kind='track' AND class='added'),count(*) FILTER (WHERE entity_kind='track' AND class='updated'),
		count(*) FILTER (WHERE entity_kind='track' AND class='missing')
		FROM (SELECT entity_kind,`+class+` AS class FROM scan_catalog_changes WHERE scan_run_id=$1) c`, scanID).
		Scan(&s.Albums.Added, &s.Albums.Updated, &s.Albums.Missing, &s.Tracks.Added, &s.Tracks.Updated, &s.Tracks.Missing); err != nil {
		t.Fatal(err)
	}
	return s
}

// 第 n 张专辑的组、发行、碟和三首曲目都用 n 推出编号，便于按段操作。
const summaryAlbumsSQL = `WITH albums AS (
	SELECT n,('10000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid AS id FROM generate_series($1::int,$2::int) n
), groups AS (INSERT INTO release_groups(id) SELECT id FROM albums
), added AS (INSERT INTO releases(id,group_id,title,artist,source_root_id) SELECT id,id,'专辑 '||n,'Artist',$3 FROM albums
), discs AS (INSERT INTO media(id,release_id,position) SELECT id,id,1 FROM albums)
INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at)
SELECT ('2000000'||p||'-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid,id,p,'曲目 '||p,'Artist',$3,n||'/'||p||'.flac',$4::timestamptz
FROM albums CROSS JOIN generate_series(1,3) p`

func summaryIDs(from, to int) (releases, tracks []string) {
	for n := from; n <= to; n++ {
		releases = append(releases, fmt.Sprintf("10000000-0000-4000-8000-%012d", n))
		for p := 1; p <= 3; p++ {
			tracks = append(tracks, fmt.Sprintf("2000000%d-0000-4000-8000-%012d", p, n))
		}
	}
	return releases, tracks
}

// 几千条变化行里，计数随登记累计，结果与按原 CASE 逐行算的相同；回滚后重做不重复计，
// 先更新后消失的对象只按最终分类计一次。终态只写新消失的行，不再改写整张变化表。
func TestPostgreSQLScanFeedbackSummaryMatchesRowClassification(t *testing.T) {
	db := feedbackDB(t)
	root, ctx := feedbackRoot(t, db), t.Context()
	f := NewScanFeedback(feedbackRun(t, db))
	feedbackExec(t, db, summaryAlbumsSQL, 1, 700, root, "2020-01-01")
	feedbackExec(t, db, `CREATE TABLE change_rewrites(kind text);
		CREATE FUNCTION record_change_rewrite() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			INSERT INTO change_rewrites VALUES(NEW.entity_kind); RETURN NULL; END $$;
		CREATE TRIGGER record_change_rewrite AFTER UPDATE ON scan_catalog_changes FOR EACH ROW EXECUTE FUNCTION record_change_rewrite()`)

	// 一次保存批：先按生产次序取前态，再改目录、登记变化。
	save := func(from, to int, change func(*sql.Tx), created, commit bool) {
		t.Helper()
		releases, tracks := summaryIDs(from, to)
		batch, err := BeginCandidateBatch(ctx, db, f.scanID, root, f, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer batch.Rollback()
		if err := f.captureBatch(ctx, batch.tx, root, feedbackInput{releases: releases, tracks: tracks}); err != nil {
			t.Fatal(err)
		}
		change(batch.tx)
		written := feedbackWritten{releases: releases, tracks: tracks}
		if created {
			written.createdIDs = releases
			written.createdTitles, written.createdArtists = make([]string, len(releases)), make([]string, len(releases))
		}
		if err := f.finishBatch(ctx, batch.tx, written); err != nil {
			t.Fatal(err)
		}
		if f.Broken() {
			t.Fatal(f.Err())
		}
		if !commit {
			batch.Rollback()
			return
		}
		if err := batch.Finish(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rename := func(from, to int, title string) func(*sql.Tx) {
		return func(tx *sql.Tx) {
			releases, tracks := summaryIDs(from, to)
			feedbackExec(t, tx, `UPDATE releases SET title=$2 WHERE id=ANY($1::uuid[])`, releases, title)
			feedbackExec(t, tx, `UPDATE tracks SET title=$2 WHERE id=ANY($1::uuid[])`, tracks, title)
		}
	}
	add := func(from, to int) func(*sql.Tx) {
		return func(tx *sql.Tx) { feedbackExec(t, tx, summaryAlbumsSQL, from, to, root, "2020-01-01") }
	}
	check := func(stage string, want ScanChangeSummary) {
		t.Helper()
		if got := f.Summary(); got != want {
			t.Fatalf("%s：报告计数 = %+v，期望 %+v", stage, got, want)
		}
		if got := classifiedRows(t, db, f.scanID); got != want {
			t.Fatalf("%s：逐行分类 = %+v，期望 %+v", stage, got, want)
		}
	}

	save(1, 200, rename(1, 200, "回滚的改名"), false, false)
	check("保存批回滚", ScanChangeSummary{})
	save(1, 200, rename(1, 200, "第一次改名"), false, true)
	save(201, 400, rename(201, 400, "第一次改名"), false, true)
	want := ScanChangeSummary{Albums: ChangeCounts{Updated: 400}, Tracks: ChangeCounts{Updated: 1200}}
	check("更新", want)
	// 再次更新同一批对象不多计。
	save(1, 50, rename(1, 50, "第二次改名"), false, true)
	check("重复更新", want)
	save(701, 800, add(701, 800), true, true)
	want.Albums.Added, want.Tracks.Added = 100, 300
	check("新增", want)

	// 201–600 与 781–800 整张消失，601–700 各少一首；其余曲目本轮观察到。
	feedbackExec(t, db, `UPDATE tracks SET observed_at=now()+interval '1 hour' FROM media m
		WHERE m.id=tracks.medium_id AND NOT (split_part(relative_path,'/',1)::int BETWEEN 201 AND 600
			OR split_part(relative_path,'/',1)::int BETWEEN 781 AND 800
			OR split_part(relative_path,'/',1)::int BETWEEN 601 AND 700 AND tracks.position=1)`)
	feedbackExec(t, db, `DELETE FROM change_rewrites`)
	want.Albums.Updated, want.Albums.Missing = 200+100, 400
	want.Tracks.Updated, want.Tracks.Missing = 600, 1200+100
	for _, commit := range []bool{false, true} {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := MarkMissingSourcesWithFeedback(ctx, tx, f.scanID, []string{root}, f); err != nil {
			t.Fatal(err)
		}
		if f.Broken() {
			t.Fatal(f.Err())
		}
		// 终态报告在提交前读取计数。
		if got := f.Summary(); got != want {
			t.Fatalf("终态事务内的计数 = %+v，期望 %+v（提交=%v）", got, want, commit)
		}
		if !commit {
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	check("消失", want)
	// 只有先更新或新增、随后消失的对象改写原行：201–400 与 781–800 各一组三曲。
	feedbackCount(t, db, `SELECT count(*) FROM change_rewrites WHERE kind='track'`, 220*3)
	feedbackCount(t, db, `SELECT count(*) FROM change_rewrites WHERE kind='album'`, 220)
}
