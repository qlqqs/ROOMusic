package library

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/library/parser/parsertest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func withScanSaveBatchSize(t *testing.T, size int) {
	t.Helper()
	oldSize, oldDuration := scanSaveBatchSize, scanSaveBatchDuration
	scanSaveBatchSize, scanSaveBatchDuration = size, time.Minute
	t.Cleanup(func() {
		scanSaveBatchSize, scanSaveBatchDuration = oldSize, oldDuration
	})
}

func TestPostgreSQLScanFeedbackBatchDurationRecapturesBefore(t *testing.T) {
	fixture := newLibraryFixture(t)
	service := scannerTestApplication(fixture)
	root := insertScannerRoot(t, fixture, "batch-duration")
	moved := batchObservation("B", "Moved Album", "Moved Track", 1)
	independent := batchObservation("C", "Independent Album", "Independent Track", 1)
	directoryOK(t, persistTestObservations(t.Context(), service, fixture, insertRunningScan(t, fixture), root, moved, independent))
	movedTrack := scanBatchText(t, fixture, `SELECT id::text FROM tracks WHERE relative_path=$1`, moved.RelativePath)
	movedRelease := releaseOfTrack(t, fixture, movedTrack)
	originalGroup := scanBatchText(t, fixture, `SELECT group_id::text FROM releases WHERE id=$1`, movedRelease)
	independentTrack := scanBatchText(t, fixture, `SELECT id::text FROM tracks WHERE relative_path=$1`, independent.RelativePath)
	independentRelease := releaseOfTrack(t, fixture, independentTrack)
	independentGroup := scanBatchText(t, fixture, `SELECT group_id::text FROM releases WHERE id=$1`, independentRelease)

	scanID := insertRunningScan(t, fixture)
	changes := ingest.NewScanFeedback(scanID)
	prepare := func(observation ingest.SourceObservation, plannedTrack, plannedRelease, joinGroup string) preparedCandidate {
		t.Helper()
		directoryOK(t, stageObservation(t.Context(), fixture.database, scanID, root.ID, observation))
		candidates := ingest.OrganizeObservations([]ingest.SourceObservation{observation})
		if len(candidates) != 1 {
			t.Fatalf("单文件组织得到 %d 个候选", len(candidates))
		}
		candidate := candidates[0]
		key := ingest.CandidateIdentity(root.ID, candidate.Anchor)
		scanBatchExec(t, fixture, `UPDATE scan_observations SET candidate_key=$4,planned=true,
			planned_track_id=NULLIF($5,'')::uuid,planned_release_id=NULLIF($6,'')::uuid
			WHERE scan_run_id=$1 AND root_id=$2 AND relative_path=$3`,
			scanID, root.ID, observation.RelativePath, key, plannedTrack, plannedRelease)
		candidate.JoinGroupID = joinGroup
		return preparedCandidate{key: key, source: ingest.PrepareCandidate(candidate, nil), keepArtwork: true}
	}
	first := prepare(batchObservation("A", "First Version", "First Track", 1), "", "", originalGroup)
	moved.Title = "Moved Track Revised"
	second := prepare(moved, movedTrack, "", "")
	independent.Title = "Independent Track Revised"
	third := prepare(independent, independentTrack, independentRelease, "")

	// 批上限仍为 50，零时间预算使实际写入一首后立即按时间收批。
	withScanSaveBatchSize(t, 50)
	scanSaveBatchDuration = 0
	saver := candidateSaver{service: service, executor: fixture.database, scanID: scanID, root: root, changes: changes}
	write := func(candidates ...preparedCandidate) {
		t.Helper()
		results, _, err := saver.writeBatch(t.Context(), candidates)
		directoryOK(t, err)
		if len(results) != 1 {
			t.Fatalf("时间截断后写入 %d 个候选，期望 1", len(results))
		}
		directoryOK(t, results[0].err)
		if changes.Broken() {
			t.Fatal(changes.Err())
		}
	}
	write(first, second, third)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_added_releases WHERE scan_run_id=$1 AND group_id_at_creation=$2`, 1, scanID, originalGroup)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_catalog_changes WHERE scan_run_id=$1`, 3, scanID)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_catalog_changes WHERE scan_run_id=$1
		AND entity_id=ANY($2::uuid[])`, 0, scanID,
		[]string{movedTrack, movedRelease, independentTrack, independentRelease, independentGroup})

	// 两批之间改组，第二批应捕获这次改组完成后的发行归属。
	regrouped := uuid.New()
	scanBatchExec(t, fixture, `INSERT INTO release_groups(id) VALUES($1)`, regrouped)
	scanBatchExec(t, fixture, `UPDATE releases SET group_id=$1 WHERE id=$2`, regrouped, movedRelease)
	write(second, third)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_catalog_changes
		WHERE scan_run_id=$1 AND entity_kind='album' AND entity_id=$2 AND existed_before AND present_before AND NOT present_after`, 1, scanID, regrouped)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_catalog_changes
		WHERE scan_run_id=$1 AND entity_kind='album' AND entity_id=$2 AND existed_before AND present_before AND present_after`, 1, scanID, originalGroup)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_catalog_changes
		WHERE scan_run_id=$1 AND entity_id=ANY($2::uuid[])`, 0, scanID, []string{independentTrack, independentRelease, independentGroup})
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks WHERE id=$1 AND title=$2`, 1, movedTrack, moved.Title)
	write(third)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_catalog_changes
		WHERE scan_run_id=$1 AND entity_id=$2 AND existed_before AND present_before AND present_after`, 1, scanID, independentTrack)
}

func scanBatchExec(t *testing.T, fixture *libraryFixture, query string, args ...any) {
	t.Helper()
	if _, err := fixture.database.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func scanBatchText(t *testing.T, fixture *libraryFixture, query string, args ...any) string {
	t.Helper()
	var got string
	if err := fixture.database.QueryRowContext(t.Context(), query, args...).Scan(&got); err != nil {
		t.Fatal(err)
	}
	return got
}

func batchObservation(scope, album, title string, position int) ingest.SourceObservation {
	return ingest.SourceObservation{
		Directory: scope, RelativePath: fmt.Sprintf("%s/%02d.flac", scope, position),
		Album: album, AlbumArtist: "Batch Artist", Artist: "Batch Artist", Title: title,
		SourceKind: "flac_vorbis_comment", TrackNumber: position, DiscNumber: 1,
	}
}

func managedArtworkFiles(t *testing.T, service *Service) map[string][]byte {
	t.Helper()
	dir := filepath.Join(service.dataDirectory, "artwork")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[string][]byte, len(entries))
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = data
	}
	return files
}

func TestPostgreSQLScanBatchCandidateSavepoint(t *testing.T) {
	fixture := newLibraryFixture(t)
	withScanSaveBatchSize(t, 50)
	service := scannerTestApplication(fixture)
	root := insertScannerRoot(t, fixture, "batch-savepoint")
	scanID := insertRunningScan(t, fixture)
	// 在封面文件已落地后拒绝 B，同时记录 A、C 是否共享一个事务。
	scanBatchExec(t, fixture, `CREATE TABLE batch_artwork_writes(title text, batch_id xid8);
	CREATE FUNCTION check_batch_artwork() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE album_title text;
	BEGIN
		SELECT title INTO STRICT album_title FROM releases WHERE id=NEW.release_id;
		IF album_title='Rejected' THEN RAISE EXCEPTION 'test artwork link rejection'; END IF;
		INSERT INTO batch_artwork_writes VALUES(album_title,pg_current_xact_id());
		RETURN NEW;
	END $$;
	CREATE TRIGGER check_batch_artwork BEFORE INSERT ON release_artworks FOR EACH ROW EXECUTE FUNCTION check_batch_artwork()`)
	first := batchObservation("A", "First", "First Song", 1)
	failed := batchObservation("B", "Rejected", "Rejected Song", 1)
	last := batchObservation("C", "Last", "Last Song", 1)
	first.Artwork = append(minimalPNGArtwork(), 1)
	failed.Artwork = append(minimalPNGArtwork(), 2)
	last.Artwork = append(minimalPNGArtwork(), 3)
	err := persistTestObservations(t.Context(), service, fixture, scanID, root, first, failed, last)
	if err == nil || !strings.Contains(err.Error(), "test artwork link rejection") {
		t.Fatalf("候选保存错误 = %v", err)
	}

	assertDatabaseCount(t, fixture, `SELECT count(DISTINCT batch_id) FROM batch_artwork_writes`, 1)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM releases`, 3)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks`, 3)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM release_groups`, 3)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND relative_path='B' AND kind='artwork_failure'`, 1, scanID)
	requireDiagnosticCount(t, fixture, scanID, "artwork_failure", 1)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM catalog_search_values WHERE field='track_title' AND normalized_value IN ('first song','rejected song','last song')`, 3)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM artist_effective_credits c JOIN artist_profiles p ON p.artist_id=c.artist_id
		WHERE c.track_id IS NOT NULL AND c.role='track_artist' AND p.effective_display_name='Batch Artist'`, 3)
	files := managedArtworkFiles(t, service)
	if len(files) != 2 {
		t.Fatalf("受管封面文件数 = %d，期望 2", len(files))
	}
	store := artwork.NewStore(service.dataDirectory)
	for _, observation := range []ingest.SourceObservation{first, last} {
		stored, err := store.Describe(observation.Artwork)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(files[stored.Key], observation.Artwork) {
			t.Errorf("%s 的受管封面缺失或内容不同", observation.Album)
		}
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM release_effective r
			JOIN catalog_field_layers l ON l.release_id=r.id AND l.track_id IS NULL AND l.field='artwork' AND l.layer='scan' AND l.shown
			WHERE r.title=$1 AND l.value->>'ref'=$2`, 1, observation.Album, stored.Key)
	}
}

func TestPostgreSQLScanBatchRefreshFailureRollsBack(t *testing.T) {
	for _, atCommit := range []bool{false, true} {
		t.Run(fmt.Sprintf("at_commit_%t", atCommit), func(t *testing.T) {
			fixture := newLibraryFixture(t)
			withScanSaveBatchSize(t, 50)
			service := scannerTestApplication(fixture)
			root := insertScannerRoot(t, fixture, "batch-refresh-failure")
			scanID := insertRunningScan(t, fixture)
			// 序列保留回滚前的调用次数，可核对两个候选都经历了原批及逐个重试。
			scanBatchExec(t, fixture, `CREATE SEQUENCE bound_batch_covers;
	CREATE FUNCTION count_batch_cover() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		PERFORM nextval('bound_batch_covers');
		RETURN NEW;
	END $$;
	CREATE TRIGGER count_batch_cover AFTER INSERT ON release_artworks FOR EACH ROW EXECUTE FUNCTION count_batch_cover();
	`)
			trigger := "CREATE TRIGGER reject_batch_search BEFORE INSERT"
			if atCommit {
				trigger = "CREATE CONSTRAINT TRIGGER reject_batch_search AFTER INSERT"
			}
			timing := ""
			if atCommit {
				timing = " DEFERRABLE INITIALLY DEFERRED"
			}
			scanBatchExec(t, fixture, `CREATE FUNCTION reject_batch_search() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
     IF NEW.field='track_title' AND NEW.normalized_value='first song' THEN RAISE EXCEPTION 'test batch search refresh rejection'; END IF;
     RETURN NEW;
   END $$; `+trigger+` ON catalog_search_values`+timing+` FOR EACH ROW EXECUTE FUNCTION reject_batch_search()`)
			first := batchObservation("A", "First", "First Song", 1)
			last := batchObservation("B", "Last", "Last Song", 1)
			first.Artwork = append(minimalPNGArtwork(), 1)
			last.Artwork = append(minimalPNGArtwork(), 2)
			err := persistTestObservations(t.Context(), service, fixture, scanID, root, first, last)
			if err == nil || !strings.Contains(err.Error(), "test batch search refresh rejection") {
				t.Fatalf("批末刷新错误 = %v", err)
			}
			assertDatabaseCount(t, fixture, `SELECT last_value FROM bound_batch_covers WHERE is_called`, 4)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics WHERE scan_run_id=$1 AND relative_path='A' AND kind='catalog_write_failure'`, 1, scanID)
			for _, table := range []string{"release_groups", "releases", "tracks", "release_artworks"} {
				assertDatabaseCount(t, fixture, `SELECT count(*) FROM `+table, 1)
			}
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM catalog_search_values WHERE field='track_title' AND normalized_value='last song'`, 1)
			stored, err := artwork.NewStore(service.dataDirectory).Describe(last.Artwork)
			if err != nil {
				t.Fatal(err)
			}
			if files := managedArtworkFiles(t, service); len(files) != 1 || !bytes.Equal(files[stored.Key], last.Artwork) {
				t.Fatal("单候选重试后应只保留成功绑定的封面")
			}
		})
	}
}

func TestPostgreSQLScanBatchArtworkProjection(t *testing.T) {
	fixture := newLibraryFixture(t)
	withScanSaveBatchSize(t, 50)
	service := scannerTestApplication(fixture)
	root := insertScannerRoot(t, fixture, "batch-artwork-projection")
	first := batchObservation("A", "First", "First Song", 1)
	last := batchObservation("B", "Last", "Last Song", 1)
	if err := persistTestObservations(t.Context(), service, fixture, insertRunningScan(t, fixture), root, first, last); err != nil {
		t.Fatal(err)
	}
	scanBatchExec(t, fixture, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		SELECT 'release',id,1,'synthetic','unmatched' FROM releases`)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM catalog_attention_items WHERE kind='artwork_missing' AND field='artwork'`, 2)

	// 统计字段层实际写入语句。逐张再调用 RefreshRelease 会增加次数。
	scanBatchExec(t, fixture, `CREATE TABLE batch_field_refreshes(n integer);
	CREATE FUNCTION count_batch_field_refresh() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		INSERT INTO batch_field_refreshes VALUES(1);
		RETURN NULL;
	END $$;
	CREATE TRIGGER count_batch_field_refresh AFTER INSERT ON catalog_field_layers
	FOR EACH STATEMENT EXECUTE FUNCTION count_batch_field_refresh()`)
	first.Artwork = append(minimalPNGArtwork(), 1)
	last.Artwork = append(minimalPNGArtwork(), 2)
	if err := persistTestObservations(t.Context(), service, fixture, insertRunningScan(t, fixture), root, first, last); err != nil {
		t.Fatal(err)
	}
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM batch_field_refreshes`, 1)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM catalog_field_layers l JOIN release_artworks a USING (release_id)
		WHERE l.track_id IS NULL AND l.field='artwork' AND l.layer='scan' AND l.shown AND l.value->>'ref'=a.storage_key`, 2)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM catalog_attention_items WHERE kind IN ('artwork_missing','artwork_unselected')`, 0)
}

func TestPostgreSQLScanBatchCatalogEquivalenceAndVersionGroups(t *testing.T) {
	var singleSnapshot string
	var singleCovers map[string][]byte
	for _, tc := range []struct {
		name       string
		size       int
		failCommit bool
	}{
		{"1", 1, false}, {"50", 50, false}, {"版本组首次提交回滚", 50, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			size := tc.size
			fixture := newLibraryFixture(t)
			withScanSaveBatchSize(t, size)
			service := scannerTestApplication(fixture)
			root := insertScannerRoot(t, fixture, "batch-equivalence")
			writeAudio(t, root, "A/01.flac", audioFile{seed: 1, title: "First Song", album: "First", track: 1})
			writeFixtureFile(t, root, "A/cover.png", append(minimalPNGArtwork(), 1))
			writeAudio(t, root, "Mixed/01.flac", audioFile{seed: 2, title: "Song", album: "Album", track: 3})
			writeFixtureFile(t, root, "Mixed/01.mp3", formatSplitMP3(3))
			writeFixtureFile(t, root, "Mixed/cover.png", append(minimalPNGArtwork(), 2))
			writeFixtureFile(t, root, "Z/01.flac", parsertest.FLACWithAudio(t, [16]byte{3}, []byte{8, 9},
				"TITLE=Last Song", "ALBUM=Last", "ARTIST=Artist", "COMPOSER=Example Composer", "TRACKNUMBER=1"))
			for _, path := range []string{"A/01.flac", "Mixed/01.flac", "Mixed/01.mp3", "Z/01.flac"} {
				setBorrowFullFileTime(t, root, path, time.Unix(1_700_000_000, 0))
			}
			scanBatchExec(t, fixture, `CREATE TABLE batch_release_writes(release_id uuid, batch_id xid8);
			CREATE FUNCTION record_batch_release() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
				INSERT INTO batch_release_writes VALUES(NEW.id,pg_current_xact_id());
				RETURN NEW;
			END $$;
			CREATE TRIGGER record_batch_release AFTER INSERT ON releases FOR EACH ROW EXECUTE FUNCTION record_batch_release()`)
			if tc.failCommit {
				// 序列不随事务回滚，只有首批提交失败；随后两个格式版本应重建并沿用同一版本组。
				scanBatchExec(t, fixture, `CREATE SEQUENCE batch_commit_attempt;
               CREATE FUNCTION fail_first_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
               IF nextval('batch_commit_attempt')=1 THEN RAISE EXCEPTION 'synthetic first commit failure'; END IF;
               RETURN NEW; END $$;
               CREATE CONSTRAINT TRIGGER fail_first_commit AFTER INSERT ON releases DEFERRABLE INITIALLY DEFERRED
               FOR EACH ROW EXECUTE FUNCTION fail_first_commit()`)
			}
			requireScanStatus(t, runBorrowFullScan(t, fixture, service, root), "succeeded")
			wantBatches := 1
			if size == 1 || tc.failCommit {
				wantBatches = 4
			}
			assertDatabaseCount(t, fixture, `SELECT count(DISTINCT batch_id) FROM batch_release_writes`, wantBatches)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM releases`, 4)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks`, 4)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM release_artworks`, 3)
			assertDatabaseCount(t, fixture, `SELECT count(*) FROM track_credits WHERE role='composer' AND name='Example Composer'`, 1)
			assertDatabaseCount(t, fixture, `SELECT count(DISTINCT group_id) FROM releases WHERE relative_directory='Mixed'`, 1)
			if size == 1 || tc.failCommit {
				assertDatabaseCount(t, fixture, `SELECT count(DISTINCT w.batch_id)
					FROM batch_release_writes w JOIN releases r ON r.id=w.release_id WHERE r.relative_directory='Mixed'`, 2)
			}
			snapshot := batchCatalogSnapshot(t, fixture)
			covers := managedArtworkFiles(t, service)
			if size == 1 {
				singleSnapshot, singleCovers = snapshot, covers
				return
			}
			if snapshot != singleSnapshot {
				t.Errorf("批大小 50 的目录快照与 1 不同\n50: %s\n 1: %s", snapshot, singleSnapshot)
			}
			if !maps.EqualFunc(covers, singleCovers, bytes.Equal) {
				t.Error("批大小 50 与 1 的受管封面文件不同")
			}
		})
	}
}

func batchCatalogSnapshot(t *testing.T, fixture *libraryFixture) string {
	t.Helper()
	// 用合成来源路径标识曲目、发行及版本组，排除数据库分配的 UUID 和写入时间。各批次独立造文件，建立时间也会不同。
	return scanBatchText(t, fixture, `WITH release_keys AS (
		SELECT m.release_id,min(t.relative_path) AS path FROM media m JOIN tracks t ON t.medium_id=m.id GROUP BY m.release_id
	), group_keys AS (
		SELECT r.group_id,min(k.path) AS path FROM releases r JOIN release_keys k ON k.release_id=r.id GROUP BY r.group_id
	), records(kind,row) AS (
		SELECT 'release',jsonb_build_array(k.path,g.path,to_jsonb(r)-ARRAY['id','group_id','source_root_id','candidate_anchor','created_at'])
			FROM release_effective r JOIN release_keys k ON k.release_id=r.id JOIN group_keys g ON g.group_id=r.group_id
		UNION ALL
		SELECT 'track',jsonb_build_array(t.relative_path,k.path,to_jsonb(t)-ARRAY['id','medium_id','source_root_id','source_identity','observed_at','source_created_at'])
			FROM track_effective t JOIN media m ON m.id=t.medium_id JOIN release_keys k ON k.release_id=m.release_id
		UNION ALL
		SELECT 'field',jsonb_build_array(k.path,t.relative_path,f.field,f.layer,f.source,f.rank,f.value,f.valid,f.shown)
			FROM catalog_field_layers f JOIN release_keys k USING(release_id) LEFT JOIN tracks t ON t.id=f.track_id
		UNION ALL
		SELECT 'track_credit',jsonb_build_array(t.relative_path,c.role,c.name,c.detail,c.source,c.position)
			FROM track_credits c JOIN tracks t ON t.id=c.track_id
		UNION ALL
		SELECT 'release_credit',jsonb_build_array(k.path,c.role,c.name,c.position)
			FROM release_credits c JOIN release_keys k USING(release_id)
		UNION ALL
		SELECT 'artist_credit',jsonb_build_array(k.path,t.relative_path,c.role,c.position,p.effective_display_name)
			FROM artist_effective_credits c JOIN artist_profiles p USING(artist_id)
			LEFT JOIN release_keys k USING(release_id) LEFT JOIN tracks t ON t.id=c.track_id
		UNION ALL
		SELECT 'search',jsonb_build_array(k.path,t.relative_path,to_jsonb(s)-ARRAY['id','release_id','track_id'])
			FROM catalog_search_values s LEFT JOIN release_keys k USING(release_id) LEFT JOIN tracks t ON t.id=s.track_id
		UNION ALL
		SELECT 'artwork',jsonb_build_array(k.path,a.storage_key,a.content_hash,a.mime_type,a.width,a.height,a.source_type)
			FROM release_artworks a JOIN release_keys k USING(release_id)
	)
	SELECT jsonb_object_agg(kind,items)::text FROM (
		SELECT kind,jsonb_agg(row ORDER BY row) AS items FROM records GROUP BY kind
	) grouped`)
}

func TestPostgreSQLScanBatchSynchronousCommitScope(t *testing.T) {
	fixture := newLibraryFixture(t)
	withScanSaveBatchSize(t, 50)
	// 测试 Compose 的默认值就是 off。只给此用例的扫描连接设定可区分的会话默认值。
	config, err := pgx.ParseConfig(fixture.databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.RuntimeParams["synchronous_commit"] = "on"
	scanDatabase := stdlib.OpenDB(*config)
	t.Cleanup(func() {
		if err := scanDatabase.Close(); err != nil {
			t.Error(err)
		}
	})
	scanFixture := *fixture
	scanFixture.database = scanDatabase
	service := scannerTestApplication(&scanFixture)
	root := insertScannerRoot(t, fixture, "batch-synchronous-commit")
	writeAudio(t, root, "A/01.flac", audioFile{seed: 1, title: "First Song", album: "First", track: 1})
	writeAudio(t, root, "B/01.flac", audioFile{seed: 2, title: "Last Song", album: "Last", track: 1})
	defaultSetting := scanBatchText(t, &scanFixture, `SHOW synchronous_commit`)
	if defaultSetting != "on" {
		t.Fatalf("测试会话默认 synchronous_commit = %q，期望 on", defaultSetting)
	}
	scanBatchExec(t, fixture, `CREATE TABLE batch_sync_events(kind text, batch_id xid8, setting text);
	CREATE FUNCTION record_batch_sync_event() RETURNS trigger LANGUAGE plpgsql AS $$
	DECLARE kind text;
	BEGIN
		IF TG_TABLE_NAME='scan_runs' THEN
			IF NEW.status<>OLD.status THEN
				kind := 'terminal';
			ELSIF NEW.phase='saving' AND NEW.phase_completed>OLD.phase_completed THEN
				kind := 'saving_progress';
			ELSE
				RETURN NEW;
			END IF;
		ELSE
			kind := TG_TABLE_NAME;
		END IF;
		INSERT INTO batch_sync_events VALUES(kind,pg_current_xact_id(),current_setting('synchronous_commit'));
		RETURN NEW;
	END $$;
	CREATE TRIGGER record_track_sync AFTER INSERT ON tracks
		FOR EACH ROW EXECUTE FUNCTION record_batch_sync_event();
	CREATE TRIGGER record_field_sync AFTER INSERT ON catalog_field_layers
		FOR EACH STATEMENT EXECUTE FUNCTION record_batch_sync_event();
	CREATE TRIGGER record_scan_sync AFTER UPDATE ON scan_runs
		FOR EACH ROW EXECUTE FUNCTION record_batch_sync_event()`)
	result, err := service.StartScan(t.Context(), StartOptions{Mode: ScanModeFull})
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := service.WaitForScans(waitCtx); err != nil {
		t.Fatal(err)
	}
	scan, err := service.GetScan(t.Context(), result.Scan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if scan.Status != "succeeded" {
		t.Fatalf("扫描终态 = %q", scan.Status)
	}
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM batch_sync_events WHERE kind='tracks' AND setting='off'`, 2)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM batch_sync_events WHERE kind='catalog_field_layers' AND setting='off'`, 1)
	assertDatabaseCount(t, fixture, `SELECT count(DISTINCT batch_id) FROM batch_sync_events WHERE kind IN ('tracks','catalog_field_layers')`, 1)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM batch_sync_events WHERE kind='saving_progress' AND setting='off'`, 1)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM batch_sync_events WHERE kind='saving_progress' AND setting<>'off'`, 0)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM batch_sync_events WHERE kind='terminal' AND setting=$1`, 1, defaultSetting)
	assertDatabaseCount(t, fixture, `SELECT count(*) FROM batch_sync_events WHERE kind='terminal' AND setting<>$1`, 0, defaultSetting)
	assertDatabaseCount(t, fixture, `SELECT count(DISTINCT batch_id) FROM batch_sync_events`, 3)
}

func TestPostgreSQLScanReadSynchronousCommitScope(t *testing.T) {
	fixture := newLibraryFixture(t)
	config, err := pgx.ParseConfig(fixture.databaseURL)
	directoryOK(t, err)
	// 测试 Compose 默认关闭同步提交，扫描连接显式使用 on。
	config.RuntimeParams["synchronous_commit"] = "on"
	database := stdlib.OpenDB(*config)
	t.Cleanup(func() { directoryOK(t, database.Close()) })
	database.SetMaxOpenConns(2)
	scanFixture := *fixture
	scanFixture.database = database
	service := scannerTestApplication(&scanFixture)
	root := insertScannerRoot(t, fixture, "read-synchronous-commit")
	path := directoryStateTrack(t, root, "Album", "Track", 1)

	directoryExec(t, fixture, `CREATE TABLE read_sync_events (kind text, pid integer, setting text);
		CREATE FUNCTION record_read_sync_event() RETURNS trigger LANGUAGE plpgsql AS $$
		DECLARE event text := TG_ARGV[0];
		BEGIN
			IF TG_TABLE_NAME='scan_runs' THEN
				IF NEW.status='incomplete' AND NEW.error_message='finalize_failed' THEN
					event := 'interruption';
				ELSIF NEW.status<>OLD.status THEN
					event := 'terminal';
				ELSIF NEW.progress_seq>OLD.progress_seq THEN
					event := CASE WHEN NEW.phase='saving' AND NEW.progress_ppm=990000 AND NEW.current_root_id IS NULL
						THEN 'final_progress' ELSE 'progress_' || NEW.phase END;
				ELSE
					RETURN NEW;
				END IF;
			END IF;
			INSERT INTO read_sync_events VALUES(event,pg_backend_pid(),current_setting('synchronous_commit'));
			RETURN NEW;
		END $$;
		CREATE TRIGGER record_read_staging AFTER INSERT OR UPDATE OF observation ON scan_observations
			FOR EACH ROW EXECUTE FUNCTION record_read_sync_event('staging');
		CREATE TRIGGER record_read_cache_insert AFTER INSERT ON library_parse_cache
			FOR EACH ROW EXECUTE FUNCTION record_read_sync_event('cache_insert');
		CREATE TRIGGER record_read_cache_update AFTER UPDATE OF observation ON library_parse_cache
			FOR EACH ROW EXECUTE FUNCTION record_read_sync_event('cache_update');
		CREATE TRIGGER record_read_scan AFTER UPDATE ON scan_runs
			FOR EACH ROW EXECUTE FUNCTION record_read_sync_event('scan');
		CREATE TRIGGER record_read_directory AFTER UPDATE OF signature ON library_directory_states
			FOR EACH ROW WHEN (NEW.signature IS NOT NULL) EXECUTE FUNCTION record_read_sync_event('directory');
		CREATE TRIGGER record_read_diagnostic AFTER INSERT ON scan_diagnostics
			FOR EACH ROW WHEN (NEW.kind='staging_write_failure') EXECUTE FUNCTION record_read_sync_event('diagnostic');
		CREATE TRIGGER record_missing_source AFTER UPDATE OF source_status ON tracks
			FOR EACH ROW WHEN (OLD.source_status='present' AND NEW.source_status='missing')
			EXECUTE FUNCTION record_read_sync_event('missing')`)

	// 同时借出两个连接，按触发器记录的 PID 核对扫描使用的物理连接。
	assertReturnedConnection := func(t *testing.T, event string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var scanPID int
		directoryOK(t, fixture.database.QueryRowContext(ctx, `SELECT pid FROM read_sync_events WHERE kind=$1`, event).Scan(&scanPID))
		var found bool
		for range 2 {
			conn, err := database.Conn(ctx)
			directoryOK(t, err)
			defer conn.Close()
			var pid int
			var setting string
			directoryOK(t, conn.QueryRowContext(ctx, `SELECT pg_backend_pid(),current_setting('synchronous_commit')`).Scan(&pid, &setting))
			if pid == scanPID {
				found = true
				if setting != "on" {
					t.Fatalf("扫描连接 PID %d 回池后 synchronous_commit = %q，期望 on", pid, setting)
				}
			}
		}
		if !found {
			t.Fatalf("从扫描连接池重新借用时找不到 PID %d", scanPID)
		}
	}

	scanDirectoryMode(t, service, ScanModeFull)
	t.Run("成功提交", func(t *testing.T) {
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='staging' AND setting='off'`, 1)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='cache_insert' AND setting='off'`, 1)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='terminal' AND setting='on'`, 1)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='directory' AND setting='on'`, 2)
		for _, kind := range []string{"progress_counting", "progress_reading_tags", "progress_organizing", "progress_saving", "final_progress"} {
			assertDatabaseCount(t, fixture, `SELECT EXISTS (SELECT FROM read_sync_events WHERE kind=$1 AND setting='off')::int`, 1, kind)
		}
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events
			WHERE setting<>CASE WHEN kind IN ('staging','cache_insert','cache_update','final_progress')
				OR left(kind,9)='progress_' THEN 'off' ELSE 'on' END`, 0)
		assertReturnedConnection(t, "staging")
	})

	t.Run("暂存写入回滚", func(t *testing.T) {
		// 数据本身存不进去只暂缓这个文件。诊断触发器在扫描清理前检查失败的观察是否已经回滚。
		directoryExec(t, fixture, `TRUNCATE read_sync_events;
			CREATE FUNCTION reject_read_staging() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				RAISE EXCEPTION '合成暂存写入失败';
			END $$;
			CREATE TRIGGER reject_read_staging AFTER INSERT ON scan_observations
				FOR EACH ROW EXECUTE FUNCTION reject_read_staging();
			CREATE FUNCTION check_rejected_read_staging() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN
				IF EXISTS (SELECT FROM scan_observations
					WHERE scan_run_id=NEW.scan_run_id AND relative_path=NEW.relative_path) THEN
					RAISE EXCEPTION '失败的观察在记录诊断前仍未回滚';
				END IF;
				RETURN NEW;
			END $$;
			CREATE TRIGGER check_rejected_read_staging BEFORE INSERT ON scan_diagnostics
				FOR EACH ROW WHEN (NEW.kind='staging_write_failure') EXECUTE FUNCTION check_rejected_read_staging()`)
		scanID := startDirectoryScan(t, service, StartOptions{Mode: ScanModeFull})
		waitDirectoryScan(t, service, scanID, "succeeded")
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_diagnostics
			WHERE scan_run_id=$1 AND kind='staging_write_failure' AND relative_path=$2`, 1, scanID, path)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_observations WHERE scan_run_id=$1`, 0, scanID)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM tracks WHERE relative_path=$1 AND source_status='present'`, 1, path)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='staging'`, 0)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='diagnostic' AND setting='on'`, 1)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='cache_update' AND setting='off'`, 1)
		assertReturnedConnection(t, "diagnostic")
	})

	t.Run("缺失对账与中断补写", func(t *testing.T) {
		directoryExec(t, fixture, `TRUNCATE read_sync_events;
			DROP TRIGGER reject_read_staging ON scan_observations`)
		// 根保留一首可扫描曲目，避免走防止未挂载目录误对账的空根保护。
		directoryStateTrack(t, root, "Keep", "Kept Track", 2)
		directoryOK(t, os.Remove(filepath.Join(root.Path, path)))
		scanDirectoryMode(t, service, ScanModeFull)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='missing' AND setting='on'`, 1)

		// 只拒绝正常终态，让扫描走独立事务的中断补写。
		directoryExec(t, fixture, `CREATE FUNCTION reject_successful_scan() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION '合成终态写入失败';
		END $$;
		CREATE TRIGGER reject_successful_scan BEFORE UPDATE ON scan_runs
			FOR EACH ROW WHEN (OLD.status='running' AND NEW.status='succeeded')
			EXECUTE FUNCTION reject_successful_scan()`)
		scanID := startDirectoryScan(t, service, StartOptions{Mode: ScanModeFull})
		waitDirectoryScan(t, service, scanID, "incomplete")
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM read_sync_events WHERE kind='interruption' AND setting='on'`, 1)
		assertReturnedConnection(t, "interruption")
	})

	t.Run("进度写入回滚", func(t *testing.T) {
		directoryExec(t, fixture, `CREATE FUNCTION reject_scan_progress() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			RAISE EXCEPTION '合成进度写入失败，synchronous_commit=%', current_setting('synchronous_commit');
		END $$;
		CREATE TRIGGER reject_scan_progress BEFORE UPDATE ON scan_runs
			FOR EACH ROW WHEN (OLD.status='running' AND NEW.status='running' AND NEW.progress_seq>OLD.progress_seq)
			EXECUTE FUNCTION reject_scan_progress()`)
		scanID := insertRunningScan(t, fixture)
		directoryExec(t, fixture, `UPDATE scan_runs SET feedback_version=1,progress_seq=0 WHERE id=$1`, scanID)
		conn, err := database.Conn(t.Context())
		directoryOK(t, err)
		defer conn.Close()
		progress := newScanFeedback(service, conn, scanID, nil)
		err = progress.writeProgress(t.Context())
		if err == nil || !strings.Contains(err.Error(), "合成进度写入失败，synchronous_commit=off") {
			t.Fatalf("进度写入错误 = %v", err)
		}
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM scan_runs WHERE id=$1 AND progress_seq=0`, 1, scanID)
		var setting string
		directoryOK(t, conn.QueryRowContext(t.Context(), `SHOW synchronous_commit`).Scan(&setting))
		if setting != "on" {
			t.Fatalf("进度事务回滚后 synchronous_commit = %q，期望 on", setting)
		}
	})
}

func TestPostgreSQLScanBatchRefreshScope(t *testing.T) {
	t.Run("共享艺人", func(t *testing.T) {
		fixture := newLibraryFixture(t)
		withScanSaveBatchSize(t, 50)
		service := scannerTestApplication(fixture)
		root := insertScannerRoot(t, fixture, "batch-shared-artist")
		first := batchObservation("A", "First", "First Song", 1)
		shared := batchObservation("B", "Shared", "Shared Song", 1)
		if err := persistTestObservations(t.Context(), service, fixture, insertRunningScan(t, fixture), root, first, shared); err != nil {
			t.Fatal(err)
		}
		sharedTrackID := presentTrackIDs(t, fixture, root.ID)[shared.RelativePath]
		// 改动共享发行的一条原始艺人证据，确认扫描其他发行时不会发布这条证据。
		scanBatchExec(t, fixture, `INSERT INTO artist_tag_evidence(track_id,role,tag_key,occurrence_index,raw_value,source_kind)
			VALUES($1,'track_artist','ARTIST',0,'Corrected Credit','flac_vorbis_comment')`, sharedTrackID)
		first.Title = "First Song Revised"
		second := batchObservation("C", "Last", "Last Song", 1)
		if err := persistTestObservations(t.Context(), service, fixture, insertRunningScan(t, fixture), root, first, second); err != nil {
			t.Fatal(err)
		}
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM artist_effective_credits c JOIN artist_profiles p USING(artist_id)
			WHERE c.track_id=$1 AND c.role='track_artist' AND p.effective_display_name='Batch Artist'`, 1, sharedTrackID)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM catalog_field_layers l JOIN release_effective r ON r.id=l.release_id
			WHERE l.track_id=$1 AND l.field='artist' AND l.shown AND l.value='"Batch Artist"'::jsonb AND r.title='Shared'`, 1, sharedTrackID)
		assertDatabaseCount(t, fixture, `SELECT count(*) FROM catalog_search_values
			WHERE track_id=$1 AND field='track_artist' AND normalized_value='batch artist'`, 1, sharedTrackID)
	})

	t.Run("合并目标与曲目移出的发行", func(t *testing.T) {
		f := newMergeScanFixture(t, 2, 2)
		withScanSaveBatchSize(t, 50)
		f.merge()
		oldPartial := batchObservation("Partial", "Partial Album", "Leaving Song", 1)
		remaining := batchObservation("Partial", "Partial Album", "Remaining Song", 2)
		oldEmpty := batchObservation("Empty", "Empty Album", "Last Leaving Song", 1)
		if err := persistTestObservations(t.Context(), f.service, f.libraryFixture, insertRunningScan(t, f.libraryFixture),
			f.root, oldPartial, remaining, oldEmpty); err != nil {
			t.Fatal(err)
		}
		trackIDs := presentTrackIDs(t, f.libraryFixture, f.root.ID)
		partialID := scanBatchText(t, f.libraryFixture, `SELECT id::text FROM releases WHERE relative_directory='Partial'`)
		emptyID := scanBatchText(t, f.libraryFixture, `SELECT id::text FROM releases WHERE relative_directory='Empty'`)
		affected := []string{f.target, partialID, emptyID}
		// 标记三个未直接写入的发行的标题投影，确认保存事务逐一从真实字段恢复。
		f.exec(`UPDATE catalog_field_layers SET value='"stale title"'::jsonb
			WHERE release_id=ANY($1::uuid[]) AND track_id IS NULL AND field='title' AND shown`, affected)
		f.exec(`UPDATE catalog_search_values SET original_value='stale title',normalized_value='stale title'
			WHERE release_id=ANY($1::uuid[]) AND field='release_title'`, affected)
		assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM release_effective WHERE id=ANY($1::uuid[]) AND title='stale title'`, 3, affected)

		// 固定规划结果只保存 B 和一个无关候选，使三个受影响发行只能经批末范围刷新。
		scanID := insertRunningScan(t, f.libraryFixture)
		for _, move := range []struct {
			observation ingest.SourceObservation
			trackID     string
		}{
			{batchObservation("B", "B", "Moved First", 3), trackIDs[oldPartial.RelativePath]},
			{batchObservation("B", "B", "Moved Second", 4), trackIDs[oldEmpty.RelativePath]},
			{batchObservation("Z", "Unrelated", "Unrelated Song", 1), ""},
		} {
			if err := stageObservation(t.Context(), f.database, scanID, f.root.ID, move.observation); err != nil {
				t.Fatal(err)
			}
			releaseID := ""
			if move.trackID != "" {
				releaseID = f.source
			}
			f.exec(`UPDATE scan_observations SET planned=true,planned_release_id=NULLIF($1,'')::uuid,planned_track_id=NULLIF($2,'')::uuid
				WHERE scan_run_id=$3 AND root_id=$4 AND relative_path=$5`, releaseID, move.trackID, scanID, f.root.ID, move.observation.RelativePath)
		}
		var stats incrementalStats
		if err := f.service.persistStagedCandidates(t.Context(), f.database, scanID, f.root, &stats); err != nil {
			t.Fatal(err)
		}
		if stats.candidatesWritten != 2 {
			t.Fatalf("候选写入 = %d，期望 2", stats.candidatesWritten)
		}
		for _, want := range []struct{ id, title, search string }{
			{f.target, "A", "a"}, {partialID, "Partial Album", "partial album"}, {emptyID, "Empty Album", "empty album"},
		} {
			assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM release_effective r
				JOIN catalog_field_layers l ON l.release_id=r.id AND l.track_id IS NULL AND l.field='title' AND l.shown
				JOIN catalog_search_values s ON s.release_id=r.id AND s.field='release_title'
				WHERE r.id=$1 AND r.title=$2 AND l.value=to_jsonb($2::text) AND s.normalized_value=$3`, 1, want.id, want.title, want.search)
		}
		moved := []string{trackIDs[oldPartial.RelativePath], trackIDs[oldEmpty.RelativePath]}
		assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM catalog_field_layers WHERE release_id=ANY($1::uuid[]) AND track_id=ANY($2::uuid[])`, 0, []string{partialID, emptyID}, moved)
		assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id=ANY($2::uuid[])
			AND field='title' AND shown AND value IN ('"Moved First"'::jsonb,'"Moved Second"'::jsonb)`, 2, f.target, moved)
		assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM catalog_search_values WHERE track_id=ANY($1::uuid[])
			AND field='track_title' AND normalized_value IN ('moved first','moved second')`, 2, moved)
		assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id=$2 AND field='title' AND shown`, 1, partialID, trackIDs[remaining.RelativePath])
		assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1`, 0, emptyID)
	})
}
