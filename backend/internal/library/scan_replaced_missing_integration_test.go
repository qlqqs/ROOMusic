package library

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type historicalSource struct {
	track, release, group string
}

func addMissingSource(t *testing.T, f *libraryFixture, root registeredRoot, path string, release historicalSource) historicalSource {
	t.Helper()
	if release.release == "" {
		release.release, release.group = uuid.New(), uuid.New()
		directoryExec(t, f, "INSERT INTO release_groups(id) VALUES($1)", release.group)
		directoryExec(t, f, "INSERT INTO releases(id,group_id,title,artist,source_root_id) VALUES($1,$2,'Old','Artist',$3)", release.release, release.group, root.ID)
	}
	release.track = uuid.New()
	directoryExec(t, f, `WITH new_medium AS (
	 INSERT INTO media(id,release_id,position) SELECT gen_random_uuid(),$4,1
	 WHERE NOT EXISTS (SELECT FROM media WHERE release_id=$4) RETURNING id,position
	), medium AS (
	 SELECT id,position FROM new_medium UNION ALL SELECT id,position FROM media WHERE release_id=$4
	)
	INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,source_status,source_kind)
	SELECT $1,id,10,'Missing','Artist',$2,$3,now()-interval '1 day','missing','flac_vorbis_comment'
	FROM medium ORDER BY position LIMIT 1`, release.track, root.ID, path, release.release)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id=$1 AND source_status='missing'", 1, release.track)
	// 真实的缺失来源都伴随目录变化；夹具直接写库，清掉该根的目录签名，让下一轮扫描重新读取。
	directoryExec(t, f, "DELETE FROM library_directory_states WHERE root_id=$1", root.ID)
	return release
}

func TestPostgreSQLScanCleansReplacedMissingSourcesAndEmptyReleases(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cleanup-replaced")
	s := scannerTestApplication(f)
	const path = "Album/01.flac"
	writeDirectoryTrack(t, root, path, "Album", 1)
	boundaryCompletedScan(t, s)

	liveID := presentTrackIDs(t, f, root.ID)[path]
	old := addMissingSource(t, f, root, path, historicalSource{})
	neverReturned := addMissingSource(t, f, root, "Absent/01.flac", historicalSource{})
	actor := addCleanupUser(t, f)
	autoOp := uuid.New()
	directoryExec(t, f, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
	 expected_revision,result_revision,before_state,after_state,response,request_id,origin)
	 VALUES($1,$2,'release_auto_correction','release',$3,gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture','{"source":"curation"}')`, autoOp, actor, old.release)
	directoryExec(t, f, "INSERT INTO operations_release_targets(operation_id,release_id) VALUES($1,$2)", autoOp, old.release)
	directoryExec(t, f, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
	 VALUES('release',$1,1,'fixture','no_match'),('lyrics',$2,1,'fixture','done')`, old.release, old.track)
	directoryExec(t, f, `INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence)
	 VALUES('release',$1,'release_match','waiting_model',1,'fixture','{}')`, old.release)
	directoryExec(t, f, `INSERT INTO release_external_values(release_id,field,source,mode,value,operation_id)
	 VALUES($1,'title','fixture','set',to_jsonb('Automatic title'::text),$2)`, old.release, autoOp)

	// 模拟旧库在规则升级前就已留下同名残留。
	directoryExec(t, f, "UPDATE scan_schedule SET parser_version=0 WHERE id=1")
	directoryOK(t, RecoverInterruptedScans(t.Context(), f.database))
	result, err := s.StartScan(t.Context(), StartOptions{Mode: ScanModeIncremental, Trigger: ScanTriggerUpgrade})
	directoryOK(t, err)
	if !result.Started {
		t.Fatalf("未开始升级扫描：%+v", result)
	}
	waitDirectoryScan(t, s, result.Scan.ID, "succeeded")

	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id=$1", 0, old.track)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM releases WHERE id=$1", 0, old.release)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM release_groups WHERE id=$1", 0, old.group)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM curation_work_states WHERE target_id IN ($1,$2)", 0, old.release, old.track)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM curation_pending_items WHERE target_id=$1", 0, old.release)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1", 0, old.release)
	requireTrackAt(t, presentTrackIDs(t, f, root.ID), path, liveID)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id=$1 AND source_status='missing'", 1, neverReturned.track)
}

func TestPostgreSQLScanMissingCleanupDistinguishesCuePositions(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cue-residuals")
	s := scannerTestApplication(f)
	writeDirectoryCUE(t, root)
	boundaryCompletedScan(t, s)

	var live, path string
	directoryOK(t, f.database.QueryRow(`SELECT id,relative_path FROM tracks
	 WHERE source_root_id=$1 AND source_kind='cue_virtual' AND cue_index_frames=0`, root.ID).Scan(&live, &path))
	for _, tc := range []struct{ offset, remaining int }{{0, 0}, {1, 1}} {
		old := addMissingSource(t, f, root, path, historicalSource{})
		directoryExec(t, f, `UPDATE tracks old SET source_kind='cue_virtual',cue_sheet_path=live.cue_sheet_path,
		 cue_parent_relative_path=live.cue_parent_relative_path,cue_index_frames=live.cue_index_frames+$3
		 FROM tracks live WHERE old.id=$1 AND live.id=$2`, old.track, live, tc.offset)
		boundaryCompletedScan(t, s)
		assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id=$1 AND source_status='missing'", tc.remaining, old.track)
		assertDatabaseCount(t, f, "SELECT COUNT(*) FROM releases WHERE id=$1", tc.remaining, old.release)
	}
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id=$1 AND source_status='present'", 1, live)
}

func addCleanupUser(t *testing.T, f *libraryFixture) string {
	t.Helper()
	actor := uuid.New()
	directoryExec(t, f, "INSERT INTO users(id,username,password_hash,role) VALUES($1,'cleanup-listener','fixture','admin')", actor)
	return actor
}

func TestPostgreSQLScanProtectsEachKindOfUserDataOnReplacedMissingSources(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "cleanup-protected")
	s := scannerTestApplication(f)
	actor, playlist, zone, op := addCleanupUser(t, f), uuid.New(), uuid.New(), uuid.New()
	directoryExec(t, f, "INSERT INTO personal_playlists(id,user_id,name) VALUES($1,$2,'Fixture')", playlist, actor)
	directoryExec(t, f, "INSERT INTO playback_devices(id,user_id,name) VALUES($1,$2,'Fixture')", zone, actor)
	directoryExec(t, f, "INSERT INTO playback_zones(id,user_id,device_id) VALUES($1,$2,$1)", zone, actor)
	// 引用日志指向无关的发行，避免日志本身掩盖每条子用例要单独验证的保护条件。
	directoryExec(t, f, `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
	 expected_revision,result_revision,before_state,after_state,response,request_id)
	 VALUES($1,$2,'release_correction','release',gen_random_uuid(),gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture')`, op, actor)

	cases := []struct{ name, seed string }{
		{"曲目收藏", "INSERT INTO favorite_tracks(user_id,track_id) SELECT actor,track FROM fixture"},
		{"曲目评分", "INSERT INTO rating_tracks(user_id,track_id,rating) SELECT actor,track,5 FROM fixture"},
		{"播放记录", "INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,started_at) SELECT actor,track,gen_random_uuid(),60,now()-interval '60 seconds' FROM fixture"},
		{"歌单条目", "INSERT INTO personal_playlist_items(id,user_id,playlist_id,track_id,order_key) SELECT gen_random_uuid(),actor,playlist,track,1 FROM fixture"},
		{"歌单撤销曲目", `INSERT INTO personal_playlist_undo(user_id,playlist_id,token,item_id,track_id,order_key,added_at,original_position,removal_revision)
		 SELECT actor,playlist,gen_random_uuid(),gen_random_uuid(),track,1,now(),1,1 FROM fixture`},
		{"歌单撤销前一首", `INSERT INTO personal_playlist_undo(user_id,playlist_id,token,item_id,track_id,previous_track_id,order_key,added_at,original_position,removal_revision)
		 SELECT actor,playlist,gen_random_uuid(),gen_random_uuid(),live,track,1,now(),1,1 FROM fixture`},
		{"播放队列", "INSERT INTO playback_queue_entries(zone_id,entry_id,position,track_id) SELECT zone,gen_random_uuid(),0,track FROM fixture"},
		{"曲目修正", "INSERT INTO track_corrections(track_id,field,mode,value,operation_id) SELECT track,'title','set',to_jsonb('Edited'::text),op FROM fixture"},
		{"发行修正", "INSERT INTO release_corrections(release_id,field,mode,value,operation_id) SELECT release,'title','set',to_jsonb('Edited'::text),op FROM fixture"},
		{"问题核对", "INSERT INTO release_issue_reviews(release_id,issue,basis,operation_id) SELECT release,'missing_tracks','{}',op FROM fixture"},
		{"人工外部对应", `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		 SELECT gen_random_uuid(),'fixture','release',release,'synthetic','manual','certain' FROM fixture`},
		{"治理操作关联", "INSERT INTO operations_release_targets(operation_id,release_id) SELECT op,release FROM fixture"},
		{"治理操作直接目标", `INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
		 expected_revision,result_revision,before_state,after_state,response,request_id)
		 SELECT gen_random_uuid(),actor,'release_correction','release',release,gen_random_uuid(),'fixture',1,2,'{}','{}','{}','fixture' FROM fixture`},
		{"默认版本", "UPDATE release_groups g SET default_release_id=fixture.release FROM fixture WHERE g.id=fixture.album"},
		{"抑制", `INSERT INTO curation_suppressions(target_type,target_id,subject,value_hash,value,created_by)
		 SELECT 'release_group_match',release,'musicbrainz','fixture','{}',actor FROM fixture`},
		{"艺人分派修正", `INSERT INTO artist_assignment_overrides(track_id,key_id,artist_id,operation_id)
		 SELECT track,k.id,k.initial_artist_id,op FROM fixture CROSS JOIN LATERAL
		 (SELECT id,initial_artist_id FROM artist_name_keys ORDER BY id LIMIT 1) k`},
		{"专辑收藏", "INSERT INTO favorite_albums(user_id,group_id) SELECT actor,album FROM fixture"},
		{"专辑评分", "INSERT INTO rating_albums(user_id,group_id,rating) SELECT actor,album,5 FROM fixture"},
		{"同组版本", "INSERT INTO releases(id,group_id,title,artist) SELECT gen_random_uuid(),album,'Sibling','Artist' FROM fixture"},
		{"发行并入", `INSERT INTO release_merges(source_release_id,target_release_id,operation_id)
		 SELECT release,(SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=fixture.live),op FROM fixture`},
	}
	for index, tc := range cases {
		writeDirectoryTrack(t, root, tc.name+"/01.flac", tc.name, byte(index+1))
	}
	boundaryCompletedScan(t, s)
	live := presentTrackIDs(t, f, root.ID)
	protected := make(map[string]historicalSource, len(cases))
	for _, tc := range cases {
		path := tc.name + "/01.flac"
		old := addMissingSource(t, f, root, path, historicalSource{})
		directoryExec(t, f, `WITH fixture(track,release,album,live,actor,playlist,zone,op) AS
		 (VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7::uuid,$8::uuid)) `+tc.seed,
			old.track, old.release, old.group, live[path], actor, playlist, zone, op)
		protected[tc.name] = old
	}
	boundaryCompletedScan(t, s)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			old := protected[tc.name]
			assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id=$1 AND source_status='missing'", 1, old.track)
			assertDatabaseCount(t, f, "SELECT COUNT(*) FROM releases WHERE id=$1 AND group_id=$2", 1, old.release, old.group)
		})
	}
}

func TestPostgreSQLScanMissingCountsExcludeReplacedPaths(t *testing.T) {
	f := newLibraryFixture(t)
	root := insertScannerRoot(t, f, "missing-counts")
	s := scannerTestApplication(f)
	const path = "Album/01.flac"
	writeDirectoryTrack(t, root, path, "Album", 1)
	boundaryCompletedScan(t, s)
	live := presentTrackIDs(t, f, root.ID)[path]
	release := releaseOfTrack(t, f, live)
	catalogStore := catalog.NewStore(f.database)
	testsupport.CompleteAttentionFixture(t, f.database, release)
	before, err := catalogStore.LoadReleaseSummary(t.Context(), release)
	directoryOK(t, err)
	replaced := addMissingSource(t, f, root, path, historicalSource{release: release})
	absent := addMissingSource(t, f, root, "Album/02.flac", historicalSource{release: release})
	actor := addCleanupUser(t, f)
	directoryExec(t, f, "INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)", actor, replaced.track)
	boundaryCompletedScan(t, s)
	assertDatabaseCount(t, f, "SELECT COUNT(*) FROM tracks WHERE id IN ($1,$2) AND source_status='missing'", 2, replaced.track, absent.track)

	governanceStore := governance.NewStore(f.database)
	page, err := governanceStore.ListIssues(t.Context(), governance.IssueListParams{Status: governance.IssueStatusOpen, Category: governance.IssueCategoryMissingTracks, Page: 1, PageSize: 10})
	directoryOK(t, err)
	if len(page.Items) != 1 || page.Items[0].Release.ID != release || page.Items[0].Open.MissingTracks != 1 {
		t.Errorf("缺失问题列表 = %+v，期望只计入未回来的曲目", page)
	}
	issues, err := governanceStore.LoadReleaseIssues(t.Context(), release)
	directoryOK(t, err)
	if issues.MissingTracks == nil || issues.MissingTracks.Count != 1 || len(issues.MissingTracks.Tracks) != 1 || issues.MissingTracks.Tracks[0].ID != absent.track {
		t.Errorf("缺失问题详情 = %+v，期望只列 %s", issues.MissingTracks, absent.track)
	}
	summary, err := catalogStore.LoadReleaseSummary(t.Context(), release)
	directoryOK(t, err)
	groups, err := catalogStore.ListReleaseGroups(t.Context(), catalog.ListParams{Page: 1, PageSize: 10})
	directoryOK(t, err)
	wantAttention := before.AttentionCount + 1
	if summary.AttentionCount != wantAttention || len(groups.Items) != 1 || groups.Items[0].AttentionCount != wantAttention {
		t.Errorf("发行需关注 = %d，专辑列表 = %+v，期望从 %d 增加 1 条", summary.AttentionCount, groups.Items, before.AttentionCount)
	}
}
