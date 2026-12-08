package ingest

import (
	"database/sql"
	"fmt"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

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
