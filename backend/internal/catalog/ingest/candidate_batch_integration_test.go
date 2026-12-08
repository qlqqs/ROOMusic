package ingest

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLScanFeedbackBatchRejectsFailedCandidates(t *testing.T) {
	db := feedbackDB(t)
	root := feedbackRoot(t, db)
	old := observation("album/old.flac", "旧曲目", 1)
	initial := NewScanFeedback(feedbackRun(t, db))
	release := feedbackPersist(t, db, initial, root, feedbackCandidate(t, db, initial.scanID, root, "", nil, old))
	oldTrack := feedbackTracks(t, db, release)[0]

	f := NewScanFeedback(feedbackRun(t, db))
	failed := observation("rejected/new.flac", "失败的新曲目", 1)
	failed.Directory, failed.Album = "rejected", "失败的新发行"
	replacement := old
	replacement.Title = "成功的替换曲目"
	shared := replacement
	shared.Title, shared.Album = "失败的替换曲目", "失败的发行标题"
	newCandidate := feedbackCandidate(t, db, f.scanID, root, "", nil, failed)
	successfulCandidate := feedbackCandidate(t, db, f.scanID, root, release, nil, replacement)
	batch, err := BeginCandidateBatch(t.Context(), db, f.scanID, root, f, []BatchCandidate{
		{CandidateWrite: PrepareCandidate(newCandidate, nil)},
		{CandidateWrite: PrepareCandidate(organizeSingleCandidate(t, shared), nil)},
		{CandidateWrite: PrepareCandidate(successfulCandidate, nil)},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Rollback()
	rejection := errors.New("合成候选回调失败")
	var failedRelease, failedGroup, failedTrack, failedReplacement string
	for i := range 2 {
		_, err := batch.Persist(t.Context(), i, func(tx *sql.Tx, id string) error {
			if i == 0 {
				failedRelease = id
				if err := tx.QueryRowContext(t.Context(), `SELECT r.group_id::text,t.id::text
					FROM releases r JOIN media m ON m.release_id=r.id JOIN tracks t ON t.medium_id=m.id
					WHERE r.id=$1 AND t.title=$2`, id, failed.Title).Scan(&failedGroup, &failedTrack); err != nil {
					return err
				}
			} else {
				// 共享发行、组和旧来源的第三个候选随后还会成功腾位。
				if err := tx.QueryRowContext(t.Context(), `SELECT t.id::text FROM tracks t
					JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND t.title=$2 AND t.source_status='present'
					AND EXISTS(SELECT FROM tracks WHERE id=$3 AND source_identity IS NULL AND source_status='missing')`,
					release, shared.Title, oldTrack).Scan(&failedReplacement); err != nil {
					return err
				}
			}
			return rejection
		})
		var rejected *CandidateRejected
		if !errors.As(err, &rejected) || !errors.Is(err, rejection) {
			t.Fatalf("第 %d 个候选错误 = %v，期望回调失败并回滚保存点", i, err)
		}
	}
	if got, err := batch.Persist(t.Context(), 2, nil); err != nil || got != release {
		t.Fatalf("成功候选发行 = %q，错误 = %v，期望 %q", got, err, release)
	}
	if err := batch.Finish(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.Broken() {
		t.Fatal(f.Err())
	}
	feedbackCount(t, db, `SELECT count(*) FROM releases WHERE id=$1`, 0, failedRelease)
	feedbackCount(t, db, `SELECT count(*) FROM release_groups WHERE id=$1`, 0, failedGroup)
	failedIDs := []string{failedRelease, failedGroup, failedTrack, failedReplacement}
	feedbackCount(t, db, `SELECT count(*) FROM tracks WHERE id=ANY($1::uuid[])`, 0, failedIDs)
	feedbackCount(t, db, `SELECT count(*) FROM scan_catalog_changes WHERE scan_run_id=$1 AND entity_id=ANY($2::uuid[])`, 0, f.scanID, failedIDs)
	feedbackCount(t, db, `SELECT count(*) FROM scan_added_releases WHERE scan_run_id=$1`, 0, f.scanID)
	feedbackCount(t, db, `SELECT count(*) FROM releases WHERE id=$1 AND title=$2`, 1, release, old.Album)
	feedbackCount(t, db, `SELECT count(*) FROM tracks WHERE title=$1 AND relative_path=$2 AND source_status='present'`, 1, replacement.Title, old.RelativePath)
	want := ScanChangeSummary{Albums: ChangeCounts{Updated: 1}, Tracks: ChangeCounts{Added: 1, Missing: 1}}
	if got := feedbackSummary(t, db, f); got != want {
		t.Fatalf("成功候选反馈 = %+v，期望 %+v", got, want)
	}
	feedbackCount(t, db, `SELECT count(*) FROM scan_catalog_changes WHERE scan_run_id=$1`, 4, f.scanID)
	feedbackCount(t, db, `SELECT count(*) FROM scan_catalog_changes WHERE scan_run_id=$1 AND entity_kind='track'
		AND entity_id=$2 AND classification='missing' AND present_before AND NOT present_after AND change_mask=$3`, 1, f.scanID, oldTrack, ChangeAvailability)
}

func TestPostgreSQLScanFeedbackBatchTempTables(t *testing.T) {
	db := feedbackDB(t)
	ctx := t.Context()
	root := feedbackRoot(t, db)
	f := NewScanFeedback(feedbackRun(t, db))
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	other, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	a := observation("album/a.flac", "A", 1)
	candidate := feedbackCandidate(t, db, f.scanID, root, "", nil, a)
	start := func(conn *sql.Conn) *CandidateBatch {
		t.Helper()
		batch, err := BeginCandidateBatch(ctx, conn, f.scanID, root, f, []BatchCandidate{{CandidateWrite: PrepareCandidate(candidate, nil)}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(batch.Rollback)
		return batch
	}
	const tables = `SELECT ARRAY(SELECT oid::bigint FROM pg_class WHERE relnamespace=pg_my_temp_schema()
		AND relname IN ('scan_feedback_scope','scan_feedback_before','scan_feedback_after','scan_feedback_changes')
		ORDER BY relname)::text`
	tableIDs := func(db queryer) string {
		t.Helper()
		var ids string
		if err := db.QueryRowContext(ctx, tables).Scan(&ids); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	rolledBack := start(conn)
	if ids := tableIDs(rolledBack.tx); strings.Count(ids, ",") != 3 {
		t.Fatalf("首批事务内临时表 OID = %v，期望四张表", ids)
	}
	if _, err := rolledBack.Persist(ctx, 0, nil); err != nil {
		t.Fatal(err)
	}
	rolledBack.Rollback()
	if ids := tableIDs(conn); ids != "{}" {
		t.Fatalf("首次建表的事务回滚后仍有临时表 %v", ids)
	}
	feedbackCount(t, db, `SELECT count(*) FROM releases`, 0)
	if ids := tableIDs(other); ids != "{}" {
		t.Fatalf("第二个连接在写入前已有反馈临时表 %v", ids)
	}

	commit := func(conn *sql.Conn) (string, string) {
		t.Helper()
		batch := start(conn)
		release, err := batch.Persist(ctx, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := batch.Finish(ctx); err != nil {
			t.Fatal(err)
		}
		if f.Broken() {
			t.Fatal(f.Err())
		}
		ids := tableIDs(conn)
		if strings.Count(ids, ",") != 3 {
			t.Fatalf("提交后临时表 OID = %v，期望四张表", ids)
		}
		var counts string
		if err := conn.QueryRowContext(ctx, `SELECT ARRAY[(SELECT count(*) FROM pg_temp.scan_feedback_scope),
			(SELECT count(*) FROM pg_temp.scan_feedback_before),(SELECT count(*) FROM pg_temp.scan_feedback_after),
			(SELECT count(*) FROM pg_temp.scan_feedback_changes)]::text`).Scan(&counts); err != nil {
			t.Fatal(err)
		}
		if counts != "{0,0,0,0}" {
			t.Fatalf("临时表提交后行数 = %v", counts)
		}
		return release, ids
	}
	release, firstIDs := commit(conn)
	feedbackCount(t, db, `SELECT count(*) FROM scan_added_releases WHERE scan_run_id=$1 AND release_id=$2`, 1, f.scanID, release)
	track := feedbackTracks(t, db, release)[0]
	a.Title = "第二批"
	candidate = feedbackCandidate(t, db, f.scanID, root, release, []string{track}, a)
	if _, ids := commit(conn); ids != firstIDs {
		t.Fatalf("同一连接跨批 OID 变化：%v → %v", firstIDs, ids)
	}
	a.Title = "换连接后的批次"
	candidate = feedbackCandidate(t, db, f.scanID, root, release, []string{track}, a)
	if _, ids := commit(other); ids == firstIDs {
		t.Fatalf("两个连接使用了相同临时表 OID：%v", ids)
	}
	f = NewScanFeedback(feedbackRun(t, db))
	a.Title = "下一轮扫描"
	candidate = feedbackCandidate(t, db, f.scanID, root, release, []string{track}, a)
	if _, ids := commit(conn); ids != firstIDs {
		t.Fatalf("同一连接跨扫描 OID 变化：%v → %v", firstIDs, ids)
	}
	want := ScanChangeSummary{Albums: ChangeCounts{Updated: 1}, Tracks: ChangeCounts{Updated: 1}}
	if got := feedbackSummary(t, db, f); got != want {
		t.Fatalf("跨扫描复用临时表的反馈 = %+v，期望 %+v", got, want)
	}
}

func TestPostgreSQLScanFeedbackBatchVersionGroupLateFavorite(t *testing.T) {
	db := feedbackDB(t)
	root := feedbackRoot(t, db)
	initial := NewScanFeedback(feedbackRun(t, db))
	old := observation("album/old.flac", "旧曲目", 1)
	oldRelease := feedbackPersist(t, db, initial, root, feedbackCandidate(t, db, initial.scanID, root, "", nil, old))
	oldTrack := feedbackTracks(t, db, oldRelease)[0]
	var oldGroup string
	if err := db.QueryRow(`SELECT group_id::text FROM releases WHERE id=$1`, oldRelease).Scan(&oldGroup); err != nil {
		t.Fatal(err)
	}
	left := observation("album/left.flac", "来源甲", 2)
	right := observation("album/right.flac", "来源乙", 3)
	left.Album, right.Album = "原交换发行", "原交换发行"
	swappedRelease := feedbackPersist(t, db, initial, root, feedbackCandidate(t, db, initial.scanID, root, "", nil, left, right))
	swappedTracks := feedbackTracks(t, db, swappedRelease)
	var swappedGroup string
	if err := db.QueryRow(`SELECT group_id::text FROM releases WHERE id=$1`, swappedRelease).Scan(&swappedGroup); err != nil {
		t.Fatal(err)
	}

	f := NewScanFeedback(feedbackRun(t, db))
	first := observation("other/first.flac", "第一批版本", 1)
	first.Directory = "other"
	firstCandidate := feedbackCandidate(t, db, f.scanID, root, "", nil, first)
	replacement := old
	replacement.Album, replacement.Title, replacement.Artist = "替换发行", "替换曲目", "创建时艺人"
	left.RelativePath, right.RelativePath = right.RelativePath, left.RelativePath
	left.Album, right.Album = replacement.Album, replacement.Album
	left.Artist, right.Artist = replacement.Artist, replacement.Artist
	secondCandidate := feedbackCandidate(t, db, f.scanID, root, oldRelease,
		[]string{oldTrack, swappedTracks[0], swappedTracks[1]}, replacement, left, right)
	// 夹具模拟规划已将内容变化的文件分配给旧身份。
	key := CandidateIdentity(root, secondCandidate.Anchor)
	feedbackExec(t, db, `UPDATE scan_observations SET candidate_key=$3,previous_release_id=$4
		WHERE scan_run_id=$1 AND relative_path=ANY($2::text[])`, f.scanID, []string{left.RelativePath, right.RelativePath}, key, swappedRelease)
	feedbackExec(t, db, `UPDATE scan_observations
		SET candidate_key=$3, content_changed=true, matched_track_id=$4, previous_release_id=$5
		WHERE scan_run_id=$1 AND relative_path=$2`,
		f.scanID, old.RelativePath, key, oldTrack, oldRelease)
	group := &CandidateVersionGroup{}
	commit := func(candidate OrganizedCandidate) string {
		t.Helper()
		batch, err := BeginCandidateBatch(t.Context(), db, f.scanID, root, f,
			[]BatchCandidate{{CandidateWrite: PrepareCandidate(candidate, nil), Group: group}})
		if err != nil {
			t.Fatal(err)
		}
		defer batch.Rollback()
		release, err := batch.Persist(t.Context(), 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := batch.Finish(t.Context()); err != nil {
			t.Fatal(err)
		}
		if f.Broken() {
			t.Fatal(f.Err())
		}
		return release
	}
	firstRelease := commit(firstCandidate)
	var newGroup string
	if err := db.QueryRow(`SELECT group_id::text FROM releases WHERE id=$1`, firstRelease).Scan(&newGroup); err != nil {
		t.Fatal(err)
	}
	if newGroup == oldGroup {
		t.Fatalf("首批新版本意外沿用旧组 %s", oldGroup)
	}
	actor := uuid.New()
	feedbackExec(t, db, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'listener','fixture','admin')`, actor)
	feedbackExec(t, db, `INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, actor, oldTrack)
	// 在批末投影写入时模拟署名变化，以区别 INSERT 时的历史值。
	feedbackExec(t, db, `CREATE FUNCTION change_published_release_artist() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN
		UPDATE releases SET artist='投影时艺人' WHERE id=NEW.release_id AND title='替换发行' AND artist='创建时艺人';
		RETURN NEW;
	END $$;
	CREATE TRIGGER change_published_release_artist AFTER INSERT ON catalog_field_layers
		FOR EACH ROW WHEN (NEW.track_id IS NULL AND NEW.field='title') EXECUTE FUNCTION change_published_release_artist()`)
	newRelease := commit(secondCandidate)
	if newRelease == oldRelease || newRelease == firstRelease {
		t.Fatalf("后到收藏应改建发行，实际使用 %s", newRelease)
	}
	feedbackCount(t, db, `SELECT count(*) FROM releases WHERE id=$1 AND group_id=$2 AND artist='投影时艺人'`, 1, newRelease, newGroup)
	feedbackCount(t, db, `SELECT count(*) FROM favorite_tracks f JOIN tracks t ON t.id=f.track_id JOIN media m ON m.id=t.medium_id
		JOIN releases r ON r.id=m.release_id WHERE f.user_id=$1 AND t.id=$2 AND t.source_status='missing'
		AND t.source_identity IS NULL AND r.id=$3 AND r.group_id=$4`, 1, actor, oldTrack, oldRelease, oldGroup)
	feedbackCount(t, db, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE m.release_id=$1 AND t.relative_path=$2 AND t.source_status='present' AND t.id<>$3`, 1, newRelease, old.RelativePath, oldTrack)
	for i, observation := range []SourceObservation{left, right} {
		feedbackCount(t, db, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id
			WHERE m.release_id=$1 AND t.id=$2 AND t.relative_path=$3 AND t.source_status='present'`, 1,
			newRelease, swappedTracks[i], observation.RelativePath)
	}
	feedbackCount(t, db, `SELECT count(*) FROM scan_added_releases WHERE scan_run_id=$1 AND group_id_at_creation=$2`, 2, f.scanID, newGroup)
	feedbackCount(t, db, `SELECT count(*) FROM scan_added_releases WHERE scan_run_id=$1 AND release_id=$2
		AND title_at_creation=$3 AND artist_at_creation=$4`, 1, f.scanID, newRelease, secondCandidate.Title, secondCandidate.Artist)
	want := ScanChangeSummary{Albums: ChangeCounts{Added: 1, Missing: 2}, Tracks: ChangeCounts{Added: 2, Updated: 2, Missing: 1}}
	if got := feedbackSummary(t, db, f); got != want {
		t.Fatalf("跨批版本组反馈 = %+v，期望 %+v", got, want)
	}
	feedbackCount(t, db, `SELECT count(*) FROM scan_catalog_changes WHERE scan_run_id=$1 AND entity_kind='album'
		AND ((entity_id=ANY($2::uuid[]) AND classification='missing') OR (entity_id=$3 AND classification='added'))`,
		3, f.scanID, []string{oldGroup, swappedGroup}, newGroup)
}

func feedbackCount(t *testing.T, db *sql.DB, query string, want int, args ...any) {
	t.Helper()
	var got int
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("%s：行数 = %d，期望 %d", query, got, want)
	}
}

func TestPostgreSQLScanFeedbackBatchMatchesIndividualCandidates(t *testing.T) {
	for _, scenario := range []struct {
		name string
		want string
	}{
		{"同一发行的两首曲目", `[["album", "", true, true, true, 1, "updated"], ["release", "", true, true, true, 1, "updated"], ["track", "album/a.flac", true, true, true, 1, "updated"], ["track", "album/b.flac", true, true, true, 1, "updated"]]`},
		{"同一曲目与发行改后恢复", `[["album", "", true, true, true, 1, "updated"], ["release", "", true, true, true, 1, "updated"], ["track", "album/a.flac", true, true, true, 1, "updated"]]`},
		{"投影前的临时署名", `[]`},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			var individual string
			for _, size := range []int{1, 50} {
				t.Run(fmt.Sprint(size), func(t *testing.T) {
					db := feedbackDB(t)
					root := feedbackRoot(t, db)
					a, b := observation("album/a.flac", "Song A", 1), observation("album/b.flac", "Song B", 2)
					a.AlbumArtist, b.AlbumArtist = "Artist", "Artist"
					if scenario.name == "投影前的临时署名" {
						a.ArtistTagEvidence = []metadata.ArtistTagEvidence{
							{Role: "track_artist", TagKey: "ARTIST", RawValue: "Published Artist", SourceKind: "flac_vorbis_comment"},
						}
					}
					initial := NewScanFeedback(feedbackRun(t, db))
					release := feedbackPersist(t, db, initial, root, feedbackCandidate(t, db, initial.scanID, root, "", nil, a, b))
					ids := feedbackTracks(t, db, release)
					f := NewScanFeedback(feedbackRun(t, db))
					first, second, secondID := a, b, ids[1]
					switch scenario.name {
					case "同一发行的两首曲目":
						first.Title, second.Title = "Song A revised", "Song B revised"
					case "同一曲目与发行改后恢复":
						first.Title, first.Album = "Temporary Song", "Temporary Album"
						second, secondID = a, ids[0]
					case "投影前的临时署名":
						// 原始写入用 Artist，艺人投影按原始证据恢复 Published Artist。
						// 两个候选的有效元数据都不变。
						second, secondID = a, ids[0]
					}
					candidates := []OrganizedCandidate{
						feedbackCandidate(t, db, f.scanID, root, release, []string{ids[0]}, first),
						feedbackCandidate(t, db, f.scanID, root, release, []string{secondID}, second),
					}
					for start := 0; start < len(candidates); start += size {
						writeFeedbackTestBatch(t, db, f, root, candidates[start:min(start+size, len(candidates))])
					}
					feedbackSummary(t, db, f)
					var got string
					if err := db.QueryRow(`SELECT COALESCE(jsonb_agg(jsonb_build_array(c.entity_kind,COALESCE(t.relative_path,''),
						c.existed_before,c.present_before,c.present_after,c.change_mask,c.classification)
						ORDER BY c.entity_kind,t.relative_path),'[]')::text
						FROM scan_catalog_changes c LEFT JOIN tracks t ON c.entity_kind='track' AND t.id=c.entity_id
						WHERE c.scan_run_id=$1`, f.scanID).Scan(&got); err != nil {
						t.Fatal(err)
					}
					want := scenario.want
					netOnly := size > 1 && scenario.name == "同一曲目与发行改后恢复"
					if netOnly {
						want = "[]"
					}
					if got != want {
						t.Errorf("反馈变化 = %s，期望 %s", got, want)
					}
					if size == 1 {
						individual = got
					} else if !netOnly && got != individual {
						t.Errorf("批量反馈变化 = %s，逐候选反馈变化 = %s", got, individual)
					}
					if scenario.name == "同一曲目与发行改后恢复" {
						var albumTitle, trackTitle string
						if err := db.QueryRow(`SELECT r.title,t.title FROM release_effective r CROSS JOIN track_effective t
							WHERE r.id=$1 AND t.id=$2`, release, ids[0]).Scan(&albumTitle, &trackTitle); err != nil {
							t.Fatal(err)
						}
						if albumTitle != a.Album || trackTitle != a.Title {
							t.Errorf("恢复后的发行与曲目 = %q / %q，期望 %q / %q", albumTitle, trackTitle, a.Album, a.Title)
						}
					}
				})
			}
		})
	}
}

func writeFeedbackTestBatch(t *testing.T, db *sql.DB, f *ScanFeedback, root string, candidates []OrganizedCandidate) {
	t.Helper()
	ctx := t.Context()
	inputs := make([]BatchCandidate, len(candidates))
	for i, c := range candidates {
		inputs[i].CandidateWrite = PrepareCandidate(c, nil)
	}
	batch, err := BeginCandidateBatch(ctx, db, f.scanID, root, f, inputs)
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Rollback()
	for i := range candidates {
		if _, err = batch.Persist(ctx, i, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err = batch.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if f.Broken() {
		t.Fatal(f.Err())
	}
}

func TestPostgreSQLScanBatchEvidenceMatchesRowInserts(t *testing.T) {
	db := feedbackDB(t)
	root := feedbackRoot(t, db)
	f := NewScanFeedback(feedbackRun(t, db))
	o := observation("album/a.flac", "Inferred Song", 3)
	o.SourceKind, o.AlbumArtist, o.Year = "flac_vorbis_comment", "Ensemble", 2024
	o.InferredFields = map[string]bool{"title": true, "disc_number": true}
	o.FieldSources = map[string]string{"title": "filename", "year": "cue"}
	o.ArtistTagEvidence = []metadata.ArtistTagEvidence{
		{Role: "track_artist", TagKey: "ARTIST", RawValue: "Artist", SourceKind: "flac_vorbis_comment", OccurrenceIndex: 0},
		{Role: "track_artist", TagKey: "ARTIST", RawValue: "Artist", SourceKind: "flac_vorbis_comment", OccurrenceIndex: 1},
		{Role: "album_artist", TagKey: "PERFORMER", RawValue: "合奏团", SourceKind: "cue", OccurrenceIndex: 0},
	}
	feedbackExec(t, db, `CREATE TABLE evidence_write_statements(table_name text);
	CREATE FUNCTION record_evidence_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		INSERT INTO evidence_write_statements VALUES(TG_TABLE_NAME);
		RETURN NULL;
	END $$;
	CREATE TRIGGER record_observation_insert AFTER INSERT ON track_observations
		FOR EACH STATEMENT EXECUTE FUNCTION record_evidence_insert();
	CREATE TRIGGER record_artist_evidence_insert AFTER INSERT ON artist_tag_evidence
		FOR EACH STATEMENT EXECUTE FUNCTION record_evidence_insert()`)
	releaseID := feedbackPersist(t, db, f, root, feedbackCandidate(t, db, f.scanID, root, "", nil, o))
	trackID := feedbackTracks(t, db, releaseID)[0]

	// 逐行写入时的固定期望，包含推断来源、显式来源、重复原值与出现顺序。
	assertEvidenceRows(t, db, `SELECT COALESCE(jsonb_agg(jsonb_build_array(field_name,value,source_kind,inferred)
		ORDER BY field_name),'[]')::text FROM track_observations WHERE track_id=$1 AND scan_run_id=$2`,
		`[["album", "Album", "flac_vorbis_comment", false], ["album_artist", "Ensemble", "flac_vorbis_comment", false], ["artist", "Artist", "flac_vorbis_comment", false], ["title", "Inferred Song", "filename", true], ["track_number", "3", "flac_vorbis_comment", false], ["year", "2024", "cue", false]]`, trackID, f.scanID)
	assertEvidenceRows(t, db, `SELECT COALESCE(jsonb_agg(jsonb_build_array(role,tag_key,occurrence_index,raw_value,source_kind)
		ORDER BY role,tag_key,occurrence_index),'[]')::text FROM artist_tag_evidence WHERE track_id=$1`,
		`[["album_artist", "PERFORMER", 0, "合奏团", "cue"], ["track_artist", "ARTIST", 0, "Artist", "flac_vorbis_comment"], ["track_artist", "ARTIST", 1, "Artist", "flac_vorbis_comment"]]`, trackID)
	assertEvidenceRows(t, db, `SELECT jsonb_agg(table_name ORDER BY table_name)::text FROM evidence_write_statements`,
		`["artist_tag_evidence", "track_observations"]`)

	f = NewScanFeedback(feedbackRun(t, db))
	o.Year, o.ArtistTagEvidence = 0, nil
	feedbackPersist(t, db, f, root, feedbackCandidate(t, db, f.scanID, root, releaseID, []string{trackID}, o))
	assertEvidenceRows(t, db, `SELECT COALESCE(jsonb_agg(field_name ORDER BY field_name),'[]')::text
		FROM track_observations WHERE track_id=$1`, `["album", "album_artist", "artist", "title", "track_number"]`, trackID)
	assertEvidenceRows(t, db, `SELECT count(*)::text FROM artist_tag_evidence WHERE track_id=$1`, "0", trackID)
}

func assertEvidenceRows(t *testing.T, db *sql.DB, query, want string, args ...any) {
	t.Helper()
	var got string
	if err := db.QueryRowContext(t.Context(), query, args...).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("证据行 = %s，期望 %s", got, want)
	}
}
