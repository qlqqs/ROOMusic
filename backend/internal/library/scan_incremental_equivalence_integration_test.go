package library

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// equivalentLibrary 是同一棵目录树的一份曲库。各份使用独立的库、相同的根编号和路径，只有扫描模式不同。
type equivalentLibrary struct {
	*mergeScanFixture
	mode string
}

func newEquivalentLibrary(t *testing.T, root registeredRoot, mode string) *equivalentLibrary {
	t.Helper()
	f := &mergeScanFixture{libraryFixture: newLibraryFixture(t), t: t, root: root, actor: uuid.New()}
	f.exec(`INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, root.ID, root.Path)
	f.exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'测试管理员','synthetic','admin')`, f.actor)
	f.service, f.logs = newIncrementalTestService(t, f.libraryFixture)
	return &equivalentLibrary{mergeScanFixture: f, mode: mode}
}

func (l *equivalentLibrary) releaseID(title string) string {
	l.t.Helper()
	id := releaseIDsByTitle(l.t, l.libraryFixture, l.root.ID)[title]
	if id == "" {
		l.t.Fatalf("%s 库没有发行 %q", l.mode, title)
	}
	return id
}

// joinGroup 把一张发行手动并到另一张所在的专辑下，返回可撤销的操作。
func (l *equivalentLibrary) joinGroup(title, target string) string {
	l.t.Helper()
	change := governance.GroupChangeRequest{ReleaseID: l.releaseID(title), Action: governance.GroupJoin}
	directoryOK(l.t, l.database.QueryRow(`SELECT edit_revision,(SELECT group_id FROM releases WHERE id=$2) FROM releases WHERE id=$1`,
		change.ReleaseID, l.releaseID(target)).Scan(&change.ExpectedRevision, &change.GroupID))
	op, err := operations.Run(l.t.Context(), l.database, operations.Spec{
		ActorID: l.actor, Type: operations.TypeReleaseGroupChange, Key: uuid.New(), Fingerprint: change.Fingerprint(), RequestID: "equivalence-group",
	}, governance.GroupChangeExecutor(change))
	directoryOK(l.t, err)
	return op.OperationID
}

func (l *equivalentLibrary) revertGroup(operation string) {
	l.t.Helper()
	kind := governance.GroupChangeOperations(curation.NewWriter(l.database, "", nil))
	_, err := operations.Run(l.t.Context(), l.database, operations.Spec{
		ActorID: l.actor, Type: operations.TypeRevert, Key: uuid.New(), Fingerprint: operation, RequestID: "equivalence-group-revert",
	}, operations.RevertExecutor(kind, operation))
	directoryOK(l.t, err)
}

// scanLooseUpload 登记一批已经发布到根目录的零散文件，并等它们的上传扫描完成。
func scanLooseUpload(t *testing.T, f *libraryFixture, s *Service, root registeredRoot, actor string, names ...string) Scan {
	t.Helper()
	batch, folder := uuid.New(), uuid.New()
	directoryExec(t, f, `INSERT INTO upload_batches(id,created_by,root_id,root_path,finished_at,status) VALUES($1,$2,$3,$4,now(),'finished')`,
		batch, actor, root.ID, root.Path)
	directoryExec(t, f, `INSERT INTO upload_folders(id,batch_id,position,status,track_count,total_bytes) VALUES($1,$2,1,'done',$3,0)`, folder, batch, len(names))
	for _, name := range names {
		info, err := os.Stat(filepath.Join(root.Path, name))
		directoryOK(t, err)
		directoryExec(t, f, `INSERT INTO upload_files(id,folder_id,relative_path,is_audio,size,received,state) VALUES($1,$2,$3,true,$4,$4,'published')`,
			uuid.New(), folder, name, info.Size())
	}
	deferred, err := s.ScanUploadBatch(t.Context(), batch)
	directoryOK(t, err)
	if deferred {
		t.Fatal("上传扫描被推迟")
	}
	return waitDirectoryScan(t, s, scanBatchText(t, f, `SELECT scan_id::text FROM upload_batches WHERE id=$1`, batch), "succeeded")
}

// equivalentSnapshot 列出扫描得到的全部结论，每条一行。两份库的随机编号换成来源锚点与路径；观察时间只比最近一轮是否看到，写入时间不比，
// 确认的变化时间和重试时间只比有没有。没有在场成员的发行不比确认状态：整树扫描没有事先记下受影响的发行，不会撤销它们的旧确认，
// 有目录范围的扫描会，两种模式历来如此。
func equivalentSnapshot(t *testing.T, l *equivalentLibrary) []string {
	t.Helper()
	rows, err := l.database.QueryContext(t.Context(), `WITH release_keys AS (
		SELECT r.id,r.group_id,coalesce(r.candidate_anchor,'')||'|'||r.title||'|'||coalesce(min(t.relative_path),'') AS key
		FROM releases r LEFT JOIN media m ON m.release_id=r.id LEFT JOIN tracks t ON t.medium_id=m.id GROUP BY r.id
	), records(kind,row) AS (
		SELECT '发行',jsonb_build_array(k.key,CASE WHEN EXISTS (SELECT FROM curation_scan_files f WHERE f.release_id=r.id) THEN
				jsonb_build_array(r.curation_confirmed,encode(r.curation_member_signature,'hex'),
				r.curation_changed_at IS NULL,r.curation_retry_at IS NULL,r.curation_confirm_failures) END,
			(SELECT jsonb_agg(p.key ORDER BY p.key) FROM release_keys p WHERE p.group_id=r.group_id),
			to_jsonb(r)-ARRAY['id','group_id','created_at','curation_confirmed','curation_member_signature','curation_changed_at','curation_attempted_change_at','curation_retry_at','curation_confirm_failures'])
			FROM releases r JOIN release_keys k USING(id)
		UNION ALL
		SELECT '碟',jsonb_build_array(k.key,m.position,m.origin_position,origin.key,
			to_jsonb(m)-ARRAY['id','release_id','origin_release_id'])
			FROM media m JOIN release_keys k ON k.id=m.release_id LEFT JOIN release_keys origin ON origin.id=m.origin_release_id
		UNION ALL
		SELECT '曲目',jsonb_build_array(t.relative_path,t.source_status,k.key,m.position,
			`+ingest.TrackObservedAtSQL+`>=(SELECT max(started_at) FROM scan_runs),to_jsonb(t)-ARRAY['id','medium_id','observed_at'])
			FROM tracks t JOIN media m ON m.id=t.medium_id JOIN release_keys k ON k.id=m.release_id
		UNION ALL
		SELECT '关注项',jsonb_build_array(k.key,a.kind,a.field,t.relative_path,a.reviewed,a.basis-'seen_at')
			FROM catalog_attention_reviews a JOIN release_keys k ON k.id=a.release_id LEFT JOIN tracks t ON t.id=a.track_id
		UNION ALL
		SELECT '关注项状态',jsonb_build_array(k.key,s.ready) FROM catalog_attention_release_state s JOIN release_keys k ON k.id=s.release_id
		UNION ALL
		SELECT '候选状态',jsonb_build_array(c.candidate_key,k.key,c.signature) FROM scan_candidate_states c JOIN release_keys k ON k.id=c.release_id
		UNION ALL
		SELECT '解析缓存',jsonb_build_array(c.relative_path,c.source_size,c.parser_version) FROM library_parse_cache c
		UNION ALL
		SELECT '目录签名',jsonb_build_array(d.directory,d.signature) FROM library_directory_states d WHERE d.signature IS NOT NULL
	) SELECT kind||' '||row::text FROM records ORDER BY 1`)
	directoryOK(t, err)
	lines, err := readScanDirectories(rows)
	directoryOK(t, err)
	return append(lines, equivalentMissingTracks(t, l)...)
}

// equivalentMissingTracks 按问题页的读法列出缺失曲目。
func equivalentMissingTracks(t *testing.T, l *equivalentLibrary) []string {
	t.Helper()
	store := governance.NewStore(l.database)
	page, err := store.ListIssues(t.Context(), governance.IssueListParams{Status: governance.IssueStatusOpen, Category: governance.IssueCategoryMissingTracks, Page: 1, PageSize: 50})
	directoryOK(t, err)
	var lines []string
	for _, item := range page.Items {
		issues, err := store.LoadReleaseIssues(t.Context(), item.Release.ID)
		directoryOK(t, err)
		if issues.MissingTracks == nil {
			t.Fatalf("%s 库的发行 %q 在缺失列表里却没有缺失曲目", l.mode, item.Release.Title)
		}
		for _, track := range issues.MissingTracks.Tracks {
			lines = append(lines, "缺失列表 "+item.Release.Title+" "+track.Source+" "+track.Title)
		}
	}
	return lines
}

func requireEquivalentSnapshots(t *testing.T, step string, incremental, full []string) {
	t.Helper()
	for i := range max(len(incremental), len(full)) {
		got, want := "（没有更多）", "（没有更多）"
		if i < len(incremental) {
			got = incremental[i]
		}
		if i < len(full) {
			want = full[i]
		}
		if got != want {
			t.Fatalf("%s：增量与整树扫描的第一处差异\n增量：%s\n整树：%s", step, got, want)
		}
	}
}

func requireDirectoryAccess(t *testing.T, root registeredRoot, dir string, mode os.FileMode) {
	t.Helper()
	full := filepath.Join(root.Path, dir)
	directoryOK(t, os.Chmod(full, mode))
	t.Cleanup(func() { _ = os.Chmod(full, 0o755) })
}

// 同一串改动逐轮扫描，增量模式跳过未变目录后的全部结论都要与每轮整树扫描相同。
func TestPostgreSQLIncrementalScanMatchesFullScan(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录权限限制")
	}
	root := registeredRoot{ID: uuid.New(), Path: t.TempDir()}
	incremental, full := newEquivalentLibrary(t, root, ScanModeIncremental), newEquivalentLibrary(t, root, ScanModeFull)
	libraries := []*equivalentLibrary{incremental, full}
	each := func(change func(*equivalentLibrary)) {
		t.Helper()
		for _, l := range libraries {
			change(l)
		}
	}
	// 每次写入的修改时间都不同且固定，目录签名和候选签名随改动变化，与运行时刻无关。
	modified := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	stamp := func(paths ...string) {
		t.Helper()
		for _, path := range paths {
			modified = modified.Add(time.Minute)
			setBorrowFullFileTime(t, root, path, modified)
		}
	}
	write := func(path, album, title string, seed byte, track int) {
		t.Helper()
		writeAudio(t, root, path, audioFile{seed: seed, title: title, album: album, track: track})
		stamp(path)
	}
	writeImage := func(titles ...string) {
		t.Helper()
		writeConfirmationSheet(t, root, "Image", titles...)
		stamp("Image/image.flac", "Image/album.cue")
	}
	confirmed := func(l *equivalentLibrary) map[string]bool {
		t.Helper()
		result := map[string]bool{}
		rows, err := l.database.QueryContext(t.Context(), `SELECT title,curation_confirmed FROM releases`)
		directoryOK(t, err)
		defer rows.Close()
		for rows.Next() {
			var title string
			var done bool
			directoryOK(t, rows.Scan(&title, &done))
			result[title] = done
		}
		directoryOK(t, rows.Err())
		return result
	}

	var before map[string]bool
	gained, lost := map[string]int{}, map[string]int{}
	// round 让两份库各扫一轮并比较。skipping 表示增量模式应当有目录按签名跳过。
	round := func(step string, skipping bool) {
		t.Helper()
		started := map[*equivalentLibrary]time.Time{}
		each(func(l *equivalentLibrary) {
			scan := scanDirectoryMode(t, l.service, l.mode)
			var at time.Time
			directoryOK(t, l.database.QueryRow(`SELECT started_at FROM scan_runs WHERE id=$1`, scan.ID).Scan(&at))
			started[l] = at
		})
		requireEquivalentSnapshots(t, step, equivalentSnapshot(t, incremental), equivalentSnapshot(t, full))
		// 发行处理完毕才有关注项。比较之后才补上，关注项由下一轮扫描自己刷新，不替扫描掩盖差异。
		each(func(l *equivalentLibrary) {
			testsupport.CompleteAttentionFixture(t, l.database, slices.Collect(maps.Values(releaseIDsByTitle(t, l.libraryFixture, root.ID)))...)
		})
		each(func(l *equivalentLibrary) {
			var skipped int
			directoryOK(t, l.database.QueryRow(`SELECT count(*) FROM library_directory_states WHERE observed_at>=$1`, started[l]).Scan(&skipped))
			if want := skipping && l == incremental; (skipped > 0) != want {
				t.Fatalf("%s：%s 库按签名跳过 %d 个目录，期望有跳过 = %t", step, l.mode, skipped, want)
			}
		})
		after := confirmed(incremental)
		for title, done := range after {
			if done && !before[title] {
				gained[title]++
			}
			if !done && before[title] {
				lost[title]++
			}
		}
		before = after
	}
	present := func(path string, want int) {
		t.Helper()
		assertDatabaseCount(t, incremental.libraryFixture, `SELECT count(*) FROM tracks WHERE source_status='present' AND relative_path=$1`, want, path)
	}
	// 整张消失的发行不可见，它的缺失曲目不进缺失列表。
	missing := func(want, listed int) {
		t.Helper()
		if got := len(equivalentMissingTracks(t, incremental)); got != listed {
			t.Fatalf("缺失列表有 %d 首，期望 %d 首", got, listed)
		}
		assertDatabaseCount(t, incremental.libraryFixture, `SELECT count(*) FROM tracks WHERE source_status='missing'`, want)
	}

	write("Plain/01.flac", "Plain", "One", 1, 1)
	write("Plain/02.flac", "Plain", "Two", 2, 2)
	write("Tags/01.flac", "Tags", "Before", 3, 1)
	write("Trim/01.flac", "Trim", "One", 4, 1)
	write("Trim/02.flac", "Trim", "Two", 5, 2)
	write("Gone/01.flac", "Gone", "One", 6, 1)
	write("Move/01.flac", "Move", "One", 7, 1)
	write("Move/02.flac", "Move", "Two", 8, 2)
	write("Target/01.flac", "Target", "One", 9, 1)
	write("Source/01.flac", "Source", "Two", 10, 1)
	write("GroupA/01.flac", "GroupA", "One", 11, 1)
	write("GroupB/01.flac", "GroupB", "Two", 12, 1)
	write("Discs/CD1/01.flac", "Discs", "Disc One", 13, 1)
	write("Discs/CD2/01.flac", "Discs", "Disc Two", 14, 1)
	write("Locked/01.flac", "Locked", "Open", 15, 1)
	write("Locked/Inside/02.flac", "Inside", "Closed", 16, 1)
	writeImage("First", "Second")
	writeDirectoryCUE(t, root)
	stamp("media/image.flac", "sheets/album.cue")

	round("首次扫描", false)
	round("没有改动，全部未定", true)
	round("没有改动，全部已确认", true)
	for title, done := range before {
		if !done {
			t.Fatalf("发行 %q 连续扫描后仍未确认", title)
		}
	}

	write("New/01.flac", "New", "One", 20, 1)
	write("New/02.flac", "New", "Two", 21, 2)
	round("新增专辑", true)
	// 上一轮新增的专辑此时在跳过的目录里、还没有确认。
	write("Tags/01.flac", "Tags", "After, Longer", 3, 1)
	round("改标签", true)
	directoryOK(t, os.Remove(filepath.Join(root.Path, "Trim/02.flac")))
	round("删文件", true)
	present("Trim/02.flac", 0)
	missing(1, 1)
	moveFixture(t, root, "Gone", "../"+filepath.Base(root.Path)+"-gone")
	round("删整个目录", true)
	missing(2, 1)
	moveFixture(t, root, "Move", "Shelf/Moved")
	round("改名移动目录", true)
	present("Shelf/Moved/01.flac", 1)
	missing(2, 1)

	each(func(l *equivalentLibrary) {
		l.target, l.source = l.releaseID("Target"), l.releaseID("Source")
		l.merge()
	})
	round("并入发行", true)
	round("并入后没有改动", true)
	var joins []string
	each(func(l *equivalentLibrary) { joins = append(joins, l.joinGroup("GroupA", "GroupB")) })
	round("手动改组", true)
	each(func(l *equivalentLibrary) { l.revertGroup(joins[0]); joins = joins[1:] })
	round("撤销改组", true)
	each(func(l *equivalentLibrary) { l.revert() })
	round("撤销并入", true)

	writeImage("First", "Second", "Third")
	round("CUE 增加一首", true)
	directoryOK(t, os.Remove(filepath.Join(root.Path, "sheets/album.cue")))
	round("删掉另一目录里的 CUE", true)
	present("media/image.flac", 1)
	write("Discs/CD3/01.flac", "Discs", "Disc Three", 22, 1)
	round("多碟专辑增加一碟", true)

	write("single.flac", "Single", "Loose", 23, 1)
	each(func(l *equivalentLibrary) {
		scanLooseUpload(t, l.libraryFixture, l.service, root, l.actor, "single.flac")
	})
	requireEquivalentSnapshots(t, "零散上传后", equivalentSnapshot(t, incremental), equivalentSnapshot(t, full))
	round("零散上传的单曲", true)

	// 领取过确认窗口、留有重试安排的发行在跳过的目录里也要得出结论。
	each(func(l *equivalentLibrary) {
		l.exec(`UPDATE releases SET curation_retry_at=now()+interval '30 minutes',curation_confirm_failures=2 WHERE title IN ('Plain','Trim')`)
	})
	round("留有重试安排", true)
	assertDatabaseCount(t, incremental.libraryFixture, `SELECT count(*) FROM releases WHERE curation_retry_at IS NOT NULL OR curation_confirm_failures<>0`, 0)

	requireDirectoryAccess(t, root, "Locked/Inside", 0)
	round("读不了的子目录", false)
	present("Locked/Inside/02.flac", 1)
	write("Plain/03.flac", "Plain", "Three", 24, 3)
	round("子目录仍读不了时另一张有改动", false)
	requireDirectoryAccess(t, root, "Locked/Inside", 0o755)
	// 上一轮有目录读不了，没有留下任何签名，这一轮仍要读完整棵树。
	round("子目录恢复", false)
	directoryOK(t, os.Rename(root.Path+"-gone", filepath.Join(root.Path, "Gone")))
	// 原样放回时整树扫描沿用没有撤销的旧确认，会早一轮确认（见 equivalentSnapshot）；大小变了两边都从头确认。
	write("Gone/01.flac", "Gone", "One, Restored", 6, 1)
	round("恢复删掉的目录", true)
	present("Gone/01.flac", 1)

	round("最后没有改动", true)
	round("最后全部已确认", true)
	for title, done := range before {
		if !done {
			t.Errorf("发行 %q 最后仍未确认", title)
		}
	}
	for _, title := range []string{"New", "Tags", "Trim", "Move", "Target", "Source", "Image", "Discs", "Single", "Inside", "Plain", "Gone"} {
		if gained[title] == 0 {
			t.Errorf("发行 %q 没有经历从未定到已确认", title)
		}
	}
	for _, title := range []string{"Tags", "Trim", "Target", "Image", "Discs", "Inside", "Plain"} {
		if lost[title] == 0 {
			t.Errorf("发行 %q 变化后没有重新确认", title)
		}
	}
}
