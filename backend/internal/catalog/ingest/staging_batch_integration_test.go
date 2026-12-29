package ingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
)

// legacyStageObservation 是攒批之前的逐条写法：先查同范围是否已有封面，再单行写入。作为批量写入的对照。
func legacyStageObservation(ctx context.Context, database StagingDB, scanID, rootID string, observation SourceObservation) error {
	scope := OrganizationScope(observation)
	observation.ArtworkScope = artworkScope(observation)
	if len(observation.Artwork) > 0 || observation.ArtworkDeferred {
		var alreadyStaged bool
		if err := database.QueryRowContext(ctx, `SELECT EXISTS (
			SELECT 1 FROM scan_observations WHERE scan_run_id=$1::uuid AND root_id=$2::uuid
			AND organization_scope=$3 AND md5(observation->>'artwork_scope')=md5($4)
			AND observation->>'artwork_scope'=$4
			AND (observation ? 'artwork' OR observation ? 'artwork_deferred'))`, scanID, rootID, scope, observation.ArtworkScope).Scan(&alreadyStaged); err != nil {
			return err
		}
		if alreadyStaged {
			observation.Artwork, observation.ArtworkMIME = nil, ""
			observation.ArtworkDeferred, observation.ArtworkRelativePath = false, ""
		}
	}
	payload, err := json.Marshal(observation)
	if err != nil {
		return err
	}
	if len(payload) > maxStagedObservationBytes {
		return errors.New("staged observation exceeds bound")
	}
	fingerprintPath := NormalizedPath(observation.RelativePath)
	if isCueObservation(observation) {
		fingerprintPath = cueParentPath(observation)
	}
	var size, modifiedAt, createdAt any
	if !observation.SourceModifiedAt.IsZero() {
		size = observation.SourceSize
		modifiedAt = observation.SourceModifiedAt.UTC().Truncate(time.Microsecond)
	}
	if !observation.SourceCreatedAt.IsZero() {
		createdAt = observation.SourceCreatedAt.UTC().Truncate(time.Microsecond)
	}
	_, err = database.ExecContext(ctx, `INSERT INTO scan_observations(scan_run_id,root_id,organization_scope,relative_path,observation,
			source_identity,fingerprint_path,source_size,source_modified_at,source_created_at,content_fingerprint,cue_index_frames,cue_end_frames)
		VALUES($1::uuid,$2::uuid,$3,$4,$5::jsonb,$6,$7,$8,$9,$10,$11,$12,$13)
		ON CONFLICT(scan_run_id,root_id,relative_path) DO UPDATE SET organization_scope=EXCLUDED.organization_scope,observation=EXCLUDED.observation,
			source_identity=EXCLUDED.source_identity,fingerprint_path=EXCLUDED.fingerprint_path,source_size=EXCLUDED.source_size,
			source_modified_at=EXCLUDED.source_modified_at,source_created_at=EXCLUDED.source_created_at,content_fingerprint=EXCLUDED.content_fingerprint,
			cue_index_frames=EXCLUDED.cue_index_frames,cue_end_frames=EXCLUDED.cue_end_frames,
			candidate_key=NULL,matched_track_id=NULL,planned_track_id=NULL,planned_release_id=NULL,previous_release_id=NULL,content_changed=FALSE,withheld=FALSE,planned=FALSE,observed_at=NOW()`,
		scanID, rootID, scope, observation.RelativePath, payload,
		SourceIdentityForObservation(rootID, observation), nullableString(fingerprintPath), size, modifiedAt, createdAt,
		nullableString(observation.ContentFingerprint), nullableCueFrame(observation.CueIndexFrames, observation.CueIndexPresent), nullableCueFrame(observation.CueEndFrames, observation.CueEndPresent))
	return err
}

// stagedRows 取一次扫描的全部暂存列，只去掉自增编号、扫描编号和写入时间。jsonb 按规范形式比较。
func stagedRows(t *testing.T, db *sql.DB, scanID string) []string {
	t.Helper()
	return projectionStrings(t, db, `SELECT (to_jsonb(o)-ARRAY['id','scan_run_id','observed_at'])::text
		FROM scan_observations o WHERE scan_run_id=$1 ORDER BY relative_path`, scanID)
}

func assertStagedRowsEqual(t *testing.T, db *sql.DB, gotScan, wantScan string, count int) {
	t.Helper()
	got, want := stagedRows(t, db, gotScan), stagedRows(t, db, wantScan)
	if len(want) != count {
		t.Fatalf("逐条写入得到 %d 行，期望 %d 行", len(want), count)
	}
	if !slices.Equal(got, want) {
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				t.Fatalf("暂存共 %d 行，逐条写入 %d 行，首处差异\n批量 %.600s\n逐条 %.600s", len(got), len(want), got[i], want[i])
			}
		}
		t.Fatalf("暂存共 %d 行，逐条写入 %d 行", len(got), len(want))
	}
}

func cueTrackObservation(t *testing.T, number, artworkWidth int) SourceObservation {
	t.Helper()
	path := fmt.Sprintf("Set/disc.cue#%02d", number)
	o := artworkPriorityObservation(t, path, "分轨专辑", artworkWidth, number == 2)
	o.SourceKind, o.CueSheetPath, o.CueParentRelativePath = "cue_virtual", "Set/disc.cue", "Set/image.flac"
	o.CueReferencedFile, o.CueISRC, o.Codec = "image.flac", "JPAB01234567", "flac"
	o.TrackNumber, o.CueIndexPresent, o.CueIndexFrames = number, true, (number-1)*750
	o.CueEndPresent, o.CueEndFrames = number < 3, number*750
	return o
}

func stagingBatchObservations(t *testing.T) []SourceObservation {
	t.Helper()
	full := artworkPriorityObservation(t, "Mixed/01.flac", "专辑甲", 1, false)
	full.SourceSize, full.SourceModifiedAt = 4096, time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.FixedZone("CST", 8*3600))
	full.SourceCreatedAt = full.SourceModifiedAt.Add(-time.Hour)
	full.ContentFingerprint, full.Codec, full.SampleRate, full.Year = "指纹一", "flac", 96000, 2024
	full.DurationSeconds, full.Genres = 12.5, []string{"Classical", "室内乐"}
	full.Credits = []metadata.Credit{{Role: "composer", Name: "作曲 <甲> & \"乙\""}}
	full.ArtistTagEvidence = []metadata.ArtistTagEvidence{{Role: "track_artist", TagKey: "ARTIST", RawValue: "测试艺人", SourceKind: "flac_vorbis_comment"}}
	full.InferredFields, full.LegacyText = map[string]bool{"title": true}, map[string][]byte{"title": {0xb2, 0xe2}}
	plain := observation("Mixed/02.flac", "没有封面", 2)
	plain.Directory, plain.SourceSize = "Mixed", 77 // 没有修改时间时大小也不入库。
	dropped := artworkPriorityObservation(t, "Mixed/03.flac", "专辑甲", 3, true)
	otherAlbum := artworkPriorityObservation(t, "Mixed/04.flac", "专辑乙", 4, true)
	// 首份封面所在路径改到别的专辑后，原范围空出，由后来者接手。
	moved := artworkPriorityObservation(t, "Mixed/01.flac", "专辑丙", 5, false)
	successor := artworkPriorityObservation(t, "Mixed/05.flac", "专辑甲", 6, false)
	// 同一路径在原范围内再次暂存：逐条写法会先看到自己的旧行，封面被去掉，范围随之空出。
	again := artworkPriorityObservation(t, "Mixed/04.flac", "专辑乙", 7, false)
	inherits := artworkPriorityObservation(t, "Mixed/06.flac", "专辑乙", 8, false)
	single := artworkPriorityObservation(t, "single.flac", "", 9, false)
	return []SourceObservation{full, plain, dropped, otherAlbum, moved, successor, again, inherits, single,
		cueTrackObservation(t, 1, 10), cueTrackObservation(t, 2, 11), cueTrackObservation(t, 3, 12)}
}

// 不论一批多大，暂存行都与逐条写入逐列相同；重复路径同时清掉旧行上的规划结果。
func TestPostgreSQLStagingBatchMatchesRowWrites(t *testing.T) {
	db := feedbackDB(t)
	root, ctx := feedbackRoot(t, db), t.Context()
	observations := stagingBatchObservations(t)
	const first, rows = 4, 10
	// 前四条写完后模拟已经规划过的行，后半批会改写其中两条。
	markPlanned := func(scan string) {
		feedbackExec(t, db, `UPDATE scan_observations SET candidate_key='旧候选',planned=true,withheld=true,content_changed=true,
			matched_track_id=$2,planned_track_id=$2,planned_release_id=$2,previous_release_id=$2 WHERE scan_run_id=$1`, scan, root)
	}
	legacy := feedbackRun(t, db)
	for i, o := range observations {
		if i == first {
			markPlanned(legacy)
		}
		if err := legacyStageObservation(ctx, db, legacy, root, o); err != nil {
			t.Fatal(err)
		}
	}
	assertEvidenceRows(t, db, `SELECT string_agg(relative_path,',' ORDER BY relative_path COLLATE "C") FROM scan_observations
		WHERE scan_run_id=$1 AND (observation ? 'artwork' OR observation ? 'artwork_deferred')`,
		"Mixed/01.flac,Mixed/05.flac,Mixed/06.flac,Set/disc.cue#01,single.flac", legacy)
	for _, size := range []int{1, 3, len(observations)} {
		t.Run(fmt.Sprintf("每批%d条", size), func(t *testing.T) {
			scan := feedbackRun(t, db)
			stager := NewObservationStager(scan, root)
			write := func(part []SourceObservation) {
				for chunk := range slices.Chunk(part, size) {
					var staged []StagedObservation
					for _, o := range chunk {
						encoded, err := EncodeObservation(root, o)
						if err != nil {
							t.Fatal(err)
						}
						staged = append(staged, encoded)
					}
					if err := stager.Write(ctx, db, staged...); err != nil {
						t.Fatal(err)
					}
				}
			}
			write(observations[:first])
			markPlanned(scan)
			write(observations[first:])
			assertStagedRowsEqual(t, db, scan, legacy, rows)
		})
	}
	t.Run("一次写完", func(t *testing.T) {
		scan, reference := feedbackRun(t, db), feedbackRun(t, db)
		var staged []StagedObservation
		for _, o := range observations {
			if err := legacyStageObservation(ctx, db, reference, root, o); err != nil {
				t.Fatal(err)
			}
			encoded, err := EncodeObservation(root, o)
			if err != nil {
				t.Fatal(err)
			}
			staged = append(staged, encoded)
		}
		if err := NewObservationStager(scan, root).Write(ctx, db, staged...); err != nil {
			t.Fatal(err)
		}
		assertStagedRowsEqual(t, db, scan, reference, rows)
	})
}

// 撤回占用者后再暂存同一封面范围，封面归新来者；没有占用封面的行被撤回时不影响范围。
func TestPostgreSQLStagingBatchDiscardFreesArtworkScope(t *testing.T) {
	db := feedbackDB(t)
	root, ctx := feedbackRoot(t, db), t.Context()
	discardFile := func(path string) func(string) ([]string, error) {
		return func(scan string) ([]string, error) {
			discarded, err := DiscardChangedFile(ctx, db, scan, root, path)
			return discarded.Paths, err
		}
	}
	for _, tc := range []struct {
		name    string
		staged  []SourceObservation
		discard func(string) ([]string, error)
		removed []string
		late    SourceObservation
		keeps   bool
	}{
		{"变化的文件占用封面", []SourceObservation{artworkPriorityObservation(t, "A/01.flac", "甲", 1, true), artworkPriorityObservation(t, "A/02.flac", "甲", 2, false)},
			discardFile("A/01.flac"), []string{"A/01.flac"}, artworkPriorityObservation(t, "A/03.flac", "甲", 3, false), true},
		{"变化的文件没有占用封面", []SourceObservation{artworkPriorityObservation(t, "A/01.flac", "甲", 1, true), artworkPriorityObservation(t, "A/02.flac", "甲", 2, false)},
			discardFile("A/02.flac"), []string{"A/02.flac"}, artworkPriorityObservation(t, "A/03.flac", "甲", 3, false), false},
		{"变化的父音频撤回整张分轨", []SourceObservation{cueTrackObservation(t, 1, 1), cueTrackObservation(t, 2, 2)},
			discardFile("Set/image.flac"), []string{"Set/disc.cue#01", "Set/disc.cue#02"}, cueTrackObservation(t, 3, 3), true},
		{"撤回 sheet", []SourceObservation{cueTrackObservation(t, 1, 1), cueTrackObservation(t, 2, 2)},
			func(scan string) ([]string, error) { return DiscardStagedSheet(ctx, db, scan, root, "Set/disc.cue") },
			[]string{"Set/disc.cue#01", "Set/disc.cue#02"}, cueTrackObservation(t, 3, 3), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			batch, legacy := feedbackRun(t, db), feedbackRun(t, db)
			stager := NewObservationStager(batch, root)
			var staged []StagedObservation
			for _, o := range tc.staged {
				encoded, err := EncodeObservation(root, o)
				if err != nil {
					t.Fatal(err)
				}
				staged = append(staged, encoded)
				if err := legacyStageObservation(ctx, db, legacy, root, o); err != nil {
					t.Fatal(err)
				}
			}
			if err := stager.Write(ctx, db, staged...); err != nil {
				t.Fatal(err)
			}
			for _, scan := range []string{batch, legacy} {
				paths, err := tc.discard(scan)
				if err != nil {
					t.Fatal(err)
				}
				slices.Sort(paths)
				if !slices.Equal(paths, tc.removed) {
					t.Fatalf("撤回的路径 = %v，期望 %v", paths, tc.removed)
				}
				if scan == batch {
					stager.Forget(paths)
				}
			}
			late, err := EncodeObservation(root, tc.late)
			if err != nil {
				t.Fatal(err)
			}
			if err := stager.Write(ctx, db, late); err != nil {
				t.Fatal(err)
			}
			if err := legacyStageObservation(ctx, db, legacy, root, tc.late); err != nil {
				t.Fatal(err)
			}
			assertStagedRowsEqual(t, db, batch, legacy, len(tc.staged)-len(tc.removed)+1)
			assertEvidenceRows(t, db, `SELECT (observation ? 'artwork' OR observation ? 'artwork_deferred')::text FROM scan_observations
				WHERE scan_run_id=$1 AND relative_path=$2`, fmt.Sprint(tc.keeps), batch, tc.late.RelativePath)
		})
	}
}
