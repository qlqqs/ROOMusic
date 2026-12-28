package library

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// trackObservation 是一首曲目自身的观察时间，以及计入所在目录后的有效观察时间。
type trackObservation struct{ own, effective time.Time }

func readTrackObservations(t *testing.T, f *libraryFixture, root registeredRoot) map[string]trackObservation {
	t.Helper()
	rows, err := f.database.QueryContext(t.Context(), `SELECT t.id::text,t.observed_at,`+ingest.TrackObservedAtSQL+` FROM tracks t WHERE source_root_id=$1`, root.ID)
	directoryOK(t, err)
	defer rows.Close()
	result := map[string]trackObservation{}
	for rows.Next() {
		var id string
		var observed trackObservation
		directoryOK(t, rows.Scan(&id, &observed.own, &observed.effective))
		result[id] = observed
	}
	directoryOK(t, rows.Err())
	return result
}

// 跳过目录里的曲目转为缺失后，“最后看到”停在转换前那一刻，不随目录之后再被看到而变。
func TestPostgreSQLMissingTrackKeepsTimeSeenInSkippedDirectory(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "last-seen")
	s, _ := newIncrementalTestService(t, f)
	const kept, removed, gone, replaced = "Album/01.flac", "Album/02.flac", "Gone/01.flac", "Replaced/01.flac"
	writeAudio(t, root, kept, audioFile{seed: 1, title: "One", album: "Album", track: 1})
	writeAudio(t, root, removed, audioFile{seed: 2, title: "Two", album: "Album", track: 2})
	directoryStateTrack(t, root, "Gone", "Gone", 3)
	directoryStateTrack(t, root, "Replaced", "Old", 4)
	for i, dir := range []string{"Pad1", "Pad2", "Pad3", "Pad4"} {
		directoryStateTrack(t, root, dir, dir, byte(20+i))
	}
	scanDirectoryMode(t, s, ScanModeFull)
	ids := presentTrackIDs(t, f, root.ID)
	album, goneRelease := releaseOfTrack(t, f, ids[kept]), releaseOfTrack(t, f, ids[gone])
	// 有个人收藏的曲目换了内容后另建身份，原曲目转为缺失；设为默认版本的发行整张消失后进认领列表。
	actor := uuid.New()
	directoryExec(t, f, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'listener','synthetic','admin')`, actor)
	directoryExec(t, f, `INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, actor, ids[replaced])
	directoryExec(t, f, `UPDATE release_groups SET default_release_id=$1 WHERE id=(SELECT group_id FROM releases WHERE id=$1)`, goneRelease)

	testsupport.CompleteAttentionFixture(t, f.database, album)

	// 没有改动的整根增量不改写任何曲目，观察只记在目录上。
	const versions = `SELECT string_agg(id::text||' '||xmin::text,',' ORDER BY id) FROM tracks`
	before := scanBatchText(t, f, versions)
	idle := scanDirectoryMode(t, s, ScanModeIncremental)
	if after := scanBatchText(t, f, versions); after != before {
		t.Error("没有改动的整根增量改写了曲目行")
	}
	if got := observedInScan(t, f, root, idle.ID); got != len(ids) {
		t.Fatalf("没有改动的一轮看到 %d 首，期望 %d 首", got, len(ids))
	}
	seen := readTrackObservations(t, f, root)
	for path, id := range ids {
		if !seen[id].effective.After(seen[id].own) {
			t.Fatalf("%s 的有效观察时间 %v 应晚于自身的 %v", path, seen[id].effective, seen[id].own)
		}
	}

	directoryOK(t, os.Remove(filepath.Join(root.Path, removed)))
	directoryOK(t, os.RemoveAll(filepath.Join(root.Path, "Gone")))
	writeAudio(t, root, replaced, audioFile{seed: 60, title: "New", album: "Replaced", track: 1})
	setBorrowFullFileTime(t, root, replaced, time.Now().Add(-10*time.Minute))
	changed := scanDirectoryMode(t, s, ScanModeIncremental)
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_directory_states WHERE root_id=$1 AND directory='Pad1'
		AND observed_at>=(SELECT started_at FROM scan_runs WHERE id=$2)`, 1, root.ID, changed.ID)

	missing := map[string]string{removed: ids[removed], gone: ids[gone], replaced: ids[replaced]}
	requireLastSeen := func(step string) {
		t.Helper()
		observed := readTrackObservations(t, f, root)
		for path, id := range missing {
			assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE id=$1 AND source_status='missing'`, 1, id)
			if want := seen[id].effective; !observed[id].own.Equal(want) || !observed[id].effective.Equal(want) {
				t.Errorf("%s：缺失的 %s 自身时间 %v、有效时间 %v，期望都是缺失前的 %v", step, path, observed[id].own, observed[id].effective, want)
			}
		}
		store := governance.NewStore(f.database)
		issues, err := store.LoadReleaseIssues(t.Context(), album)
		directoryOK(t, err)
		want := seen[ids[removed]].effective
		if issues.MissingTracks == nil || len(issues.MissingTracks.Tracks) != 1 || !issues.MissingTracks.Tracks[0].LastSeenAt.Equal(want) {
			t.Errorf("%s：问题核对的缺失曲目 = %+v，期望一首、最后看到 %v", step, issues.MissingTracks, want)
		}
		page, err := store.ListIssues(t.Context(), governance.IssueListParams{Status: governance.IssueStatusOpen, Category: governance.IssueCategoryMissingTracks, Page: 1, PageSize: 20})
		directoryOK(t, err)
		var listed []time.Time
		for _, item := range page.Items {
			if item.Release.ID != album {
				continue
			}
			var entries []struct {
				Kind  string `json:"kind"`
				Basis struct {
					LastSeenAt time.Time `json:"last_seen_at"`
				} `json:"basis"`
			}
			directoryOK(t, json.Unmarshal(item.Issues, &entries))
			for _, entry := range entries {
				if entry.Kind == "missing" {
					listed = append(listed, entry.Basis.LastSeenAt)
				}
			}
		}
		if len(listed) != 1 || !listed[0].Equal(want) {
			t.Errorf("%s：问题列表的最后看到 = %v，期望 %v", step, listed, want)
		}
		claims, err := store.ListClaims(t.Context(), governance.ClaimListParams{Page: 1, PageSize: 20})
		directoryOK(t, err)
		found := false
		for _, entry := range claims.Items {
			if entry.Release.ID == goneRelease {
				found = true
				if want := seen[ids[gone]].effective; !entry.LastSeenAt.Equal(want) {
					t.Errorf("%s：认领列表的最后看到 = %v，期望 %v", step, entry.LastSeenAt, want)
				}
			}
		}
		if !found {
			t.Errorf("%s：整张消失的发行不在认领列表", step)
		}
	}
	requireLastSeen("转为缺失后")

	again := scanDirectoryMode(t, s, ScanModeIncremental)
	assertDatabaseCount(t, f, `SELECT count(*) FROM library_directory_states WHERE root_id=$1 AND directory IN ('Album','Replaced')
		AND observed_at>=(SELECT started_at FROM scan_runs WHERE id=$2)`, 2, root.ID, again.ID)
	requireLastSeen("所在目录再次跳过后")
}

// 已变目录过半回退整树时，签名命中的目录不改写缓存标记；预遍历之后才从中删掉的文件，缓存仍要清掉。
func TestPostgreSQLWholeTreeFallbackKeepsUnchangedCacheMarks(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cache-marks")
	s, logs := newIncrementalTestService(t, f)
	a := directoryStateTrack(t, root, "A", "Track A", 1)
	b := directoryStateTrack(t, root, "B", "Track B", 2)
	same := directoryStateTrack(t, root, "Same", "Track Same", 3)
	racing := directoryStateTrack(t, root, "Racing", "Track Racing", 4)
	const deleted = "Racing/02.flac"
	writeAudio(t, root, deleted, audioFile{seed: 5, title: "Deleted", album: "Racing", track: 2})
	const dropped = "B/02.flac"
	writeAudio(t, root, dropped, audioFile{seed: 6, title: "Dropped", album: "B", track: 2})
	first := scanDirectoryMode(t, s, ScanModeFull)
	ids := presentTrackIDs(t, f, root.ID)

	updateDirectoryStateTrack(t, root, "A", "Changed A", 1)
	directoryOK(t, os.Remove(filepath.Join(root.Path, dropped)))
	writeFixtureFile(t, root, "notes.txt", []byte("root metadata"))
	// 五个目录变了三个。预遍历结束、登记目录占位时停住，再从签名已经命中的目录里删掉一个文件。
	gate := beginDirectoryGate(t, f)
	const lock = 8197
	_, err := gate.tx.ExecContext(t.Context(), `SELECT pg_advisory_xact_lock($1)`, lock)
	directoryOK(t, err)
	directoryExec(t, f, `CREATE FUNCTION wait_for_deletion() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN PERFORM pg_advisory_xact_lock(8197); RETURN NULL; END $$;
		CREATE TRIGGER wait_for_deletion BEFORE INSERT ON library_directory_states FOR EACH STATEMENT EXECUTE FUNCTION wait_for_deletion()`)
	id := startDirectoryScan(t, s, StartOptions{Mode: ScanModeIncremental})
	gate.wait(t)
	directoryOK(t, os.Remove(filepath.Join(root.Path, deleted)))
	gate.release(t)
	waitDirectoryScan(t, s, id, "succeeded")

	if summary := logs.summary(t, id, root.ID); summary.ParseCacheHits == 0 || summary.FilesParsed != 1 {
		t.Fatalf("应当整树遍历、只重新解析改过的一首：%+v", summary)
	}
	cache := readIncrementalTestCache(t, f, root)
	if cache[same].SeenScanID != first.ID {
		t.Errorf("签名命中目录的缓存标记 = %q，期望保持首次扫描的 %s", cache[same].SeenScanID, first.ID)
	}
	for _, path := range []string{a, b} {
		if cache[path].SeenScanID != id {
			t.Errorf("已变目录里 %s 的缓存标记 = %q，期望改为本轮 %s", path, cache[path].SeenScanID, id)
		}
	}
	for _, path := range []string{deleted, dropped} {
		if _, ok := cache[path]; ok {
			t.Errorf("已删的 %s 仍有解析缓存", path)
		}
		assertDatabaseCount(t, f, `SELECT count(*) FROM tracks WHERE id=$1 AND source_status='missing'`, 1, ids[path])
	}
	requireTrackAt(t, presentTrackIDs(t, f, root.ID), racing, ids[racing])
}

// mergingFingerprinter 在读到指定音频时执行 action，用来在扫描进行中改动曲库。
type mergingFingerprinter struct {
	delegate rootFingerprinter
	path     string
	action   func()
}

func (f mergingFingerprinter) Fingerprint(ctx context.Context, path string) (string, error) {
	if path == f.path {
		f.action()
	}
	return f.delegate.Fingerprint(ctx, path)
}

// 扫描途中并入的两张发行都在按签名跳过的目录里，收尾时仍要按新成员重算。
func TestPostgreSQLMergeDuringScanRecomputesSkippedRelease(t *testing.T) {
	f := newMergeScanFixture(t, 2, 2)
	f.scan()
	assertReleaseConfirmation(t, f.libraryFixture, "A", true)
	assertReleaseConfirmation(t, f.libraryFixture, "B", true)
	alone := confirmationSignature(t, f.libraryFixture, "A")

	const trigger = "New/01.flac"
	writeAudio(t, f.root, trigger, audioFile{seed: 200, zeroMD5: true, title: "New", album: "New", track: 1})
	merged := false
	f.service.fingerprinter = func(root registeredRoot) ingest.Fingerprinter {
		return mergingFingerprinter{delegate: rootFingerprinter{root: root}, path: trigger, action: func() {
			if !merged {
				merged = true
				f.merge()
			}
		}}
	}
	scan := scanDirectoryMode(t, f.service, ScanModeIncremental)
	if !merged {
		t.Fatal("扫描没有读到触发并入的音频")
	}
	f.checkMergedMembers(t, scan.ID)
	together := confirmationSignature(t, f.libraryFixture, "A")
	if string(together) == string(alone) {
		t.Fatal("扫描途中并入后，收尾没有按新成员重算签名")
	}
	assertReleaseConfirmation(t, f.libraryFixture, "A", false)
	f.scan()
	assertReleaseConfirmation(t, f.libraryFixture, "A", true)
	if got := confirmationSignature(t, f.libraryFixture, "A"); string(got) != string(together) {
		t.Error("下一轮重读并入的目录后签名又变了")
	}
}

// checkMergedMembers 核对并入的四首曲目都没有进本轮的读取范围，仍算本轮看到。
func (f *mergeScanFixture) checkMergedMembers(t *testing.T, scanID string) {
	t.Helper()
	assertDatabaseCount(t, f.libraryFixture, `SELECT count(*) FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND t.source_status='present'
		AND t.observed_at<(SELECT started_at FROM scan_runs WHERE id=$2)
		AND `+ingest.TrackObservedAtSQL+`>=(SELECT started_at FROM scan_runs WHERE id=$2)`, 4, f.target, scanID)
}

// 局部扫描的目录读不了时，保住的子目录不在读过的范围里，其中的发行仍要参与确认。
func TestPostgreSQLHeldSubtreeOutsideScopeJoinsConfirmation(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "held-subtree")
	root.revision = 1
	s := scannerTestApplication(f)
	const inside = "Artist/Live/01.flac"
	writeAudio(t, root, "Artist/01.flac", audioFile{seed: 1, title: "One", album: "Studio", track: 1})
	writeAudio(t, root, inside, audioFile{seed: 2, title: "Two", album: "Live", track: 1})
	directoryStateTrack(t, root, "Other", "Other", 3)
	scanDirectoryMode(t, s, ScanModeFull)
	scanDirectoryMode(t, s, ScanModeIncremental)
	for _, album := range []string{"Studio", "Live", "Other"} {
		assertReleaseConfirmation(t, f, album, true)
	}

	requireDirectoryAccess(t, root, "Artist", 0)
	scan := waitDirectoryScan(t, s, startDirectoryScan(t, s, scopedDirectoryOptions(root, []string{"Artist"}, nil)), "succeeded")
	assertTrackObservedInScan(t, f, scan.ID, root.ID, inside)
	requireNoMissingTracks(t, f, root.ID)
	// 读不了的目录算作成员，已确认的发行要重新等一个窗口；范围外的发行不受影响。
	assertReleaseConfirmation(t, f, "Live", false)
	assertReleaseConfirmation(t, f, "Studio", false)
	assertReleaseConfirmation(t, f, "Other", true)
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE title='Live' AND curation_changed_at>=(SELECT started_at FROM scan_runs WHERE id=$1)`, 1, scan.ID)
}

// 零散上传的文件在登记根下，不参与缺失对账，发行仍要在上传扫描收尾时进入确认窗口，并由后续确认扫描得出结论。
func TestPostgreSQLLooseUploadEntersConfirmation(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "loose-upload")
	s := scannerTestApplication(f)
	actor := uuid.New()
	directoryExec(t, f, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'uploader','synthetic','admin')`, actor)
	writeAudio(t, root, "existing.flac", audioFile{seed: 1, title: "Existing", album: "Existing", track: 1})
	directoryStateTrack(t, root, "Album", "Album", 2)
	scanDirectoryMode(t, s, ScanModeFull)

	writeAudio(t, root, "single.flac", audioFile{seed: 3, title: "Single", album: "Single", track: 1})
	scan := scanLooseUpload(t, f, s, root, actor, "single.flac")
	assertTrackObservedInScan(t, f, scan.ID, root.ID, "single.flac")
	requireNoMissingTracks(t, f, root.ID)
	assertReleaseConfirmation(t, f, "Single", false)
	// 收尾确认与终态同一事务，窗口从那一刻算起；没有进入确认时停在写入发行的时刻。
	assertDatabaseCount(t, f, `SELECT count(*) FROM releases WHERE title='Single' AND curation_changed_at=(SELECT finished_at FROM scan_runs WHERE id=$1)`, 1, scan.ID)

	ageConfirmationWindows(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	ageConfirmationWindows(t, f)
	runScheduledConfirmation(t, f, s, "succeeded")
	assertReleaseConfirmation(t, f, "Single", true)
}
