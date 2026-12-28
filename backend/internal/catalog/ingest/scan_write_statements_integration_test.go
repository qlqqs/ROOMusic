package ingest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// fingerprintWriteCounter 数出写入计算结果的语句。
type fingerprintWriteCounter struct {
	*sql.DB
	writes int
}

func (db *fingerprintWriteCounter) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if strings.Contains(query, "SET content_fingerprint=f.value") {
		db.writes++
	}
	return db.DB.ExecContext(ctx, query, args...)
}

type pageFingerprinter map[string]error

func (f pageFingerprinter) Fingerprint(_ context.Context, path string) (string, error) {
	if err, ok := f[path]; ok {
		return "", err
	}
	return "指纹:" + path, nil
}

// 一页的指纹合成一条语句写入。失败与变化的文件之前算出的结果先落库，它们的范围照旧暂缓或撤回。
func TestPostgreSQLPlanStagedRootWritesFingerprintsByPage(t *testing.T) {
	db := feedbackDB(t)
	scan, root := feedbackRun(t, db), feedbackRoot(t, db)
	const directories, files = 12, 10
	want := map[string]string{}
	stager := NewObservationStager(scan, root)
	for d := 1; d <= directories; d++ {
		var staged []StagedObservation
		for i := 1; i <= files; i++ {
			o := observation(fmt.Sprintf("album%02d/%02d.flac", d, i), fmt.Sprintf("Song %d", i), i)
			o.Directory, o.Album = fmt.Sprintf("album%02d", d), fmt.Sprintf("Album %d", d)
			encoded, err := EncodeObservation(root, o)
			if err != nil {
				t.Fatal(err)
			}
			staged = append(staged, encoded)
			want[o.RelativePath] = "指纹:" + o.RelativePath + "|false"
		}
		if err := stager.Write(t.Context(), db, staged...); err != nil {
			t.Fatal(err)
		}
	}
	const failed, changed, empty = "album03/05.flac", "album06/02.flac", "album09/01.flac"
	// 与逐条写入相同：失败前的四首已有指纹，失败及其后的不写，整个范围扣下。
	for i := 1; i <= files; i++ {
		path := fmt.Sprintf("album03/%02d.flac", i)
		want[path] = "|true"
		if i < 5 {
			want[path] = "指纹:" + path + "|true"
		}
	}
	delete(want, changed)
	want[empty] = "|false"

	counter := &fingerprintWriteCounter{DB: db}
	plan, err := PlanStagedRoot(t.Context(), counter, scan, root, PlanOptions{Mode: "full", WalkComplete: true, Concurrency: 4,
		Fingerprinter: pageFingerprinter{failed: errors.New("读取失败"), changed: ErrSourceChanged, empty: nil}})
	if err != nil {
		t.Fatal(err)
	}
	// 首页 100 个文件里失败、变化各一个；撤回后从头再取，剩下没有内容的一个和次页的 20 个。
	if plan.FingerprintsComputed != 98+21 || plan.FingerprintFailures != 1 || plan.ChangedSourceHolds != 1 {
		t.Errorf("规划计数 = %+v", plan)
	}
	if want := []PlanDiagnostic{{failed, PlanDiagnosticFingerprintFailure, "无法读取音频内容以计算指纹"}}; !slices.Equal(plan.Diagnostics, want) {
		t.Errorf("诊断 = %+v，期望 %+v", plan.Diagnostics, want)
	}
	// 首页被失败和变化各切开一次，次页一条。
	if counter.writes != 4 {
		t.Errorf("写入指纹用了 %d 条语句，期望 4 条", counter.writes)
	}
	rows := projectionStrings(t, db, `SELECT relative_path||'='||COALESCE(content_fingerprint,'')||'|'||withheld FROM scan_observations WHERE scan_run_id=$1`, scan)
	if len(rows) != len(want) {
		t.Fatalf("暂存 %d 行，期望 %d 行", len(rows), len(want))
	}
	for _, row := range rows {
		path, state, _ := strings.Cut(row, "=")
		if state != want[path] {
			t.Errorf("%s 的指纹与扣下状态 = %q，期望 %q", path, state, want[path])
		}
	}
	assertEvidenceRows(t, db, `SELECT string_agg(relative_path,',') FROM scan_held_sources WHERE scan_run_id=$1`, changed, scan)
}

// 腾位一次取出仍会沿用的持有者，结果与逐个持有者查暂存表相同。
func TestPostgreSQLScanVacateSourceIdentitiesMatchesPerHolder(t *testing.T) {
	db := feedbackDB(t)
	root, ctx := feedbackRoot(t, db), t.Context()
	scan, otherScan := feedbackRun(t, db), feedbackRun(t, db)
	_, medium := scanLockMedium(t, db, root, "Album")
	const holders = 6
	ids, identities := make([]string, holders), make([]string, holders)
	for i := range holders {
		ids[i], identities[i] = uuid.New(), fmt.Sprintf("identity-%d", i+1)
		status := "present"
		if i == 5 {
			status = "missing"
		}
		feedbackExec(t, db, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_identity,source_status,observed_at)
			VALUES($1,$2,$3,'Song','Artist',$4,$5,$6,$7,now())`, ids[i], medium, i+1, root, fmt.Sprintf("%d.flac", i+1), identities[i], status)
	}
	planned := func(scan, path, track string) {
		if err := StageObservation(ctx, db, scan, root, observation(path, "Song", 1)); err != nil {
			t.Fatal(err)
		}
		feedbackExec(t, db, `UPDATE scan_observations SET planned=true,planned_track_id=$3 WHERE scan_run_id=$1 AND relative_path=$2`, scan, path, track)
	}
	// 前三首在同一候选内轮换文件名，第五首由本轮另一候选沿用；第四首只在别的扫描里规划过，不算。
	for i, track := range []string{ids[1], ids[2], ids[0]} {
		planned(scan, fmt.Sprintf("album/%d.flac", i+1), track)
	}
	planned(scan, "other/5.flac", ids[4])
	planned(otherScan, "other/4.flac", ids[3])
	tracks := candidateTracks{ids: []string{ids[1], ids[2], ids[0], uuid.New(), uuid.New(), uuid.New()}, identities: identities}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	state := func() []string {
		return projectionStrings(t, tx, `SELECT position||':'||COALESCE(source_identity,'空')||':'||source_status FROM tracks ORDER BY position`)
	}
	feedbackExec(t, tx, `SAVEPOINT compare`)
	feedbackExec(t, tx, `UPDATE tracks SET source_identity=NULL,
		source_status=CASE WHEN EXISTS (SELECT 1 FROM scan_observations planned
			WHERE planned.scan_run_id=$2::uuid AND planned.root_id=$3::uuid AND planned.planned_track_id=tracks.id)
			THEN source_status ELSE 'missing' END WHERE id=ANY($1::uuid[])`, ids, scan, root)
	legacy := state()
	feedbackExec(t, tx, `ROLLBACK TO SAVEPOINT compare`)
	visibility, err := tracks.vacateSourceIdentities(ctx, tx, scan, root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1:空:present", "2:空:present", "3:空:present", "4:空:missing", "5:空:present", "6:空:missing"}
	if got := state(); !slices.Equal(got, want) || !slices.Equal(legacy, want) {
		t.Errorf("腾位后 = %v，逐个持有者 = %v，期望 %v", got, legacy, want)
	}
	// 第二、三首在轮换中已经先搬走，不单独刷新可见性。
	if want := []string{ids[0], ids[3], ids[4], ids[5]}; !slices.Equal(visibility, want) {
		t.Errorf("要刷新可见性的持有者 = %v，期望 %v", visibility, want)
	}
}

// 同一候选内三首轮换文件名：曲目编号跟着内容走，没有曲目消失。
func TestPostgreSQLScanVacateRotatedNamesKeepsTracks(t *testing.T) {
	f := newProjectionFixture(t)
	album := newProjectionAlbum("轮换", 3)
	f.scan(album)
	rotated := []string{album.tracks[1], album.tracks[2], album.tracks[0]}
	album.tracks = slices.Clone(rotated)
	f.scan(album)
	for i, track := range rotated {
		assertEvidenceRows(t, f.db, `SELECT relative_path||'|'||source_status||'|'||(source_identity IS NOT NULL) FROM tracks WHERE id=$1`,
			album.observations[i].RelativePath+"|present|true", track)
	}
}

// 附件由一条语句写入，次序和字段与逐行写入相同；重扫时整份替换，nil 保留原清单。
func TestPostgreSQLScanAttachmentsMatchRowInserts(t *testing.T) {
	db := feedbackDB(t)
	root, ctx := feedbackRoot(t, db), t.Context()
	files := []Attachment{
		{RelativePath: "album/z.png", Kind: "image", Format: "png", Width: 30, Height: 20},
		{RelativePath: "album/内页.pdf", Kind: "document"},
		{RelativePath: "album/a.jpg", Kind: "image", Format: "jpeg", Width: 1, Height: 4000},
	}
	feedbackExec(t, db, `CREATE TABLE attachment_statements(rows integer);
		CREATE FUNCTION record_attachment_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			INSERT INTO attachment_statements SELECT count(*) FROM added; RETURN NULL; END $$;
		CREATE TRIGGER record_attachment_insert AFTER INSERT ON release_attachments
		REFERENCING NEW TABLE AS added FOR EACH STATEMENT EXECUTE FUNCTION record_attachment_insert()`)
	f := NewScanFeedback(feedbackRun(t, db))
	release, tracks := "", []string(nil)
	save := func(attachments []Attachment) {
		t.Helper()
		c := feedbackCandidate(t, db, f.scanID, root, release, tracks, observation("album/01.flac", "Song", 1))
		batch, err := BeginCandidateBatch(ctx, db, f.scanID, root, f, []BatchCandidate{{CandidateWrite: PrepareCandidate(c, attachments)}})
		if err != nil {
			t.Fatal(err)
		}
		defer batch.Rollback()
		if release, err = batch.Persist(ctx, 0, nil); err != nil {
			t.Fatal(err)
		}
		if err := batch.Finish(ctx); err != nil {
			t.Fatal(err)
		}
		tracks = feedbackTracks(t, db, release)
	}
	const rowsSQL = `SELECT COALESCE(jsonb_agg((to_jsonb(a)-'release_id') ORDER BY ctid),'[]')::text FROM release_attachments a WHERE release_id=$1`
	save(files)
	assertEvidenceRows(t, db, `SELECT string_agg(rows::text,',') FROM attachment_statements`, "3")
	reference, _ := scanLockMedium(t, db, root, "逐行写入")
	for _, file := range files {
		feedbackExec(t, db, `INSERT INTO release_attachments(release_id,relative_path,kind,image_format,width,height) VALUES($1,$2,$3,$4,$5,$6)`,
			reference, file.RelativePath, file.Kind, nullableString(file.Format), nullablePositiveInt(file.Width), nullablePositiveInt(file.Height))
	}
	assertEvidenceRows(t, db, rowsSQL, projectionStrings(t, db, rowsSQL, reference)[0], release)
	save(nil)
	assertEvidenceRows(t, db, rowsSQL, projectionStrings(t, db, rowsSQL, reference)[0], release)
	save(files[1:2])
	assertEvidenceRows(t, db, rowsSQL, `[{"kind": "document", "width": null, "height": null, "image_format": null, "relative_path": "album/内页.pdf"}]`, release)
	save([]Attachment{})
	assertEvidenceRows(t, db, rowsSQL, `[]`, release)
}
