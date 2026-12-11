package curation

import (
	"database/sql"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLLocalScopeConnectedEvidence(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "roomusic_local_scope_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	t.Run("平铺目录只完整读取连通发行", func(t *testing.T) {
		f := newLocalScopeFixture(t, db)
		first := f.release("开头艺人")
		f.track(first, "下载/甲/02.flac", "共同专辑", "2")
		bridge := f.release("桥接艺人")
		f.track(bridge, "下载/乙/01.flac", "共同专辑", "1")
		last := f.release("桥接艺人")
		f.track(last, "下载/丙/01.flac", "另一专辑", "1")
		sameDir := f.release("其他艺人")
		f.track(sameDir, "下载/丙/02.flac", "同目录的发行", "2")
		f.operation(sameDir, "release_group_change")
		garbled, inferred := f.release("乱码艺人"), f.release("推断艺人")
		garbledTrack := f.track(garbled, "下载/乱码/01.flac", "共同专辑", "1")
		inferredTrack := f.track(inferred, "下载/推断/01.flac", "共同专辑", "1")
		f.exec(`UPDATE track_observations SET source_kind='garbled' WHERE track_id=$1`, garbledTrack)
		f.exec(`UPDATE track_observations SET inferred=true WHERE track_id=$1`, inferredTrack)
		const unrelated = 80
		for i := range unrelated {
			name := fmt.Sprintf("无关发行%02d", i)
			f.track(f.release(name), "下载/"+name+"/01.flac", name, "1")
		}
		ids, want := []string{first}, []string{first, bridge, last, sameDir}
		previous := f.readAllCandidates(ids)
		if len(previous.entries) != unrelated+6 || len(previous.files) != unrelated+6 {
			t.Fatalf("旧路径应完整读取 %d 张候选，证据 %d 张，文件 %d 首", unrelated+6, len(previous.entries), len(previous.files))
		}
		f.check(ids, want, map[string]bool{sameDir: true}, previous)
		// 批量输入还应保留互不相连的范围及其顺序。
		ids = []string{garbled, first}
		f.check(ids, append(want, garbled), map[string]bool{sameDir: true}, f.readAllCandidates(ids))
	})

	t.Run("多目录发行通过同目录相连", func(t *testing.T) {
		f := newLocalScopeFixture(t, db)
		multi, sameDir, sibling := f.release("同一艺人"), f.release("同一艺人"), f.release("同一艺人")
		f.track(multi, "套装/一/01.flac", "套装专辑", "1")
		f.track(multi, "套装/二/02.flac", "套装专辑", "2")
		f.track(sameDir, "套装/二/03.flac", "同目录专辑", "3")
		f.track(sibling, "套装/三/01.flac", "套装专辑", "1")
		ids := []string{multi}
		f.check(ids, []string{multi, sameDir}, nil, f.readAllCandidates(ids))
	})

	t.Run("管家人工归组保留保护并停止自动投影", func(t *testing.T) {
		f := newLocalScopeFixture(t, db)
		first, grouped := f.release("艺人一"), f.release("艺人二")
		f.track(first, "分组/一/01.flac", "共同专辑", "1")
		f.track(grouped, "分组/二/01.flac", "共同专辑", "1")
		f.operation(grouped, "local_model_grouping")
		ids := []string{first}
		scopes := f.check(ids, []string{first, grouped}, map[string]bool{grouped: true}, f.readAllCandidates(ids))
		if !slices.ContainsFunc(scopes[0].Releases, func(r localRelease) bool { return r.ID == grouped && r.stewardGrouped }) {
			t.Fatalf("发行 %s 缺少管家人工归组标记", grouped)
		}
		automatic, err := localScopes(t.Context(), f.tx, ids, nil)
		if err != nil || len(automatic) != 0 {
			t.Fatalf("人工归组后的自动范围数 = %d，错误 %v，期望 0", len(automatic), err)
		}
	})

	t.Run("CUE 父文件与普通文件相连且忽略 missing 曲目", func(t *testing.T) {
		f := newLocalScopeFixture(t, db)
		first, physical, sibling, unrelated := f.release("艺人一"), f.release("艺人二"), f.release("艺人三"), f.release("艺人四")
		cue := f.track(first, "下载/虚拟轨/01.flac", "共同专辑", "1")
		f.exec(`UPDATE tracks SET source_kind='cue_virtual',cue_sheet_path='下载/实际专辑/Image.cue',
 cue_parent_relative_path='下载/实际专辑/Image.flac',cue_index_frames=0 WHERE id=$1`, cue)
		missing := f.track(first, "下载/旧目录/02.flac", "旧专辑", "2")
		f.exec(`UPDATE tracks SET source_status='missing' WHERE id=$1`, missing)
		f.track(physical, "下载/实际专辑/02.flac", "同目录专辑", "2")
		f.track(sibling, "下载/另一版/01.flac", "共同专辑", "1")
		f.track(unrelated, "下载/无关/01.flac", "旧专辑", "1")
		ids := []string{first}
		f.check(ids, []string{first, physical, sibling}, nil, f.readAllCandidates(ids))
	})

	const commonArtist = "共同艺人"
	for _, tc := range []struct {
		name, releaseArtist, scanArtist, layer, layerValue, trackNumber, peerArtist string
		connected                                                                   bool
	}{
		{name: "scan 层专辑艺人", releaseArtist: "列中艺人", scanArtist: commonArtist, trackNumber: "1", peerArtist: commonArtist, connected: true},
		{name: "无专辑艺人层回退发行艺人", releaseArtist: commonArtist, trackNumber: "1", peerArtist: commonArtist, connected: true},
		{name: "manual 层关闭艺人键", releaseArtist: commonArtist, scanArtist: commonArtist, layer: "manual", layerValue: commonArtist, trackNumber: "1", peerArtist: commonArtist},
		{name: "model 层专辑艺人", releaseArtist: "列中艺人", scanArtist: "扫描艺人", layer: "model", layerValue: commonArtist, trackNumber: "1", peerArtist: commonArtist, connected: true},
		{name: "model 层空专辑艺人", releaseArtist: commonArtist, scanArtist: commonArtist, layer: "model", trackNumber: "1", peerArtist: commonArtist},
		{name: "无曲号层", releaseArtist: commonArtist, peerArtist: commonArtist},
		{name: "曲号层为非数字", releaseArtist: commonArtist, trackNumber: "非数字", peerArtist: commonArtist},
		{name: "不是第 1 轨", releaseArtist: commonArtist, trackNumber: "2", peerArtist: commonArtist},
		{name: "未知艺人", releaseArtist: "Unknown Artist", trackNumber: "1", peerArtist: "Unknown Artist"},
		{name: "合辑艺人", releaseArtist: "Various Artists", trackNumber: "1", peerArtist: "Various Artists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newLocalScopeFixture(t, db)
			first, peer := f.release(tc.releaseArtist), f.release(tc.peerArtist)
			f.track(first, "唱片/一/01.flac", "甲专辑", tc.trackNumber)
			f.track(peer, "唱片/二/01.flac", "乙专辑", "1")
			if tc.scanArtist != "" {
				f.albumArtist(first, "scan", tc.scanArtist, 100)
			}
			if tc.layer != "" {
				f.albumArtist(first, tc.layer, tc.layerValue, 1)
			}
			ids, want := []string{first}, []string{first}
			if tc.connected {
				want = append(want, peer)
			}
			f.check(ids, want, nil, f.readAllCandidates(ids))
		})
	}
}

type localScopeFixture struct {
	t                 *testing.T
	tx                *sql.Tx
	root, scan, actor string
	mediaByRelease    map[string]string
}

func newLocalScopeFixture(t *testing.T, db *sql.DB) *localScopeFixture {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	f := &localScopeFixture{
		t: t, tx: tx, root: uuid.New(), scan: uuid.New(), actor: uuid.New(),
		mediaByRelease: map[string]string{},
	}
	f.exec(`INSERT INTO library_roots(id,path,status) VALUES($1,$2,'active')`, f.root, t.TempDir())
	f.exec(`INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, f.scan)
	f.exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'local-scope-admin','synthetic','admin')`, f.actor)
	return f
}

func (f *localScopeFixture) exec(query string, args ...any) {
	f.t.Helper()
	if _, err := f.tx.ExecContext(f.t.Context(), query, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *localScopeFixture) release(artist string) string {
	f.t.Helper()
	release, medium := uuid.New(), uuid.New()
	f.exec(`WITH album_group AS (INSERT INTO release_groups(id) VALUES(gen_random_uuid()) RETURNING id),
 album AS (INSERT INTO releases(id,group_id,title,artist,source_root_id,candidate_anchor,candidate_kind)
 SELECT $1,id,'合成发行',$2,$3,$1::uuid::text,'ordinary_directory' FROM album_group RETURNING id)
 INSERT INTO media(id,release_id,position,title) SELECT $4,id,1,'合成碟' FROM album`, release, artist, f.root, medium)
	f.exec(`INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,'title','scan','',100,'"合成发行"',true,true)`, release)
	f.mediaByRelease[release] = medium
	return release
}

func (f *localScopeFixture) track(release, relativePath, album, trackNumber string) string {
	f.t.Helper()
	trackID := uuid.New()
	f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,observed_at,source_kind)
 VALUES($1,$2,1,'合成曲目','合成曲目艺人',1,$3,$4,'present',now(),'physical')`, trackID, f.mediaByRelease[release], f.root, relativePath)
	f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,value,source_kind)
 VALUES($1,$2,'album',$3,'tag')`, trackID, f.scan, album)
	if trackNumber != "" {
		f.exec(`INSERT INTO catalog_field_layers(release_id,track_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,$2,'track_number','scan','tag',100,to_jsonb($3::text),true,true)`, release, trackID, trackNumber)
	}
	return trackID
}

func (f *localScopeFixture) albumArtist(release, layer, value string, rank int) {
	f.t.Helper()
	f.exec(`INSERT INTO catalog_field_layers(release_id,field,layer,source,rank,value,valid,shown)
 VALUES($1,'album_artist',$2,'',$3,to_jsonb($4::text),true,false)`, release, layer, rank, value)
}

func (f *localScopeFixture) operation(release, kind string) {
	f.t.Helper()
	f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,
 expected_revision,result_revision,before_state,after_state,response,request_id,origin)
 VALUES(gen_random_uuid(),$1,$2,'release',$3,gen_random_uuid(),'local-scope',1,2,'{}','{}','{}','local-scope','{"source":"chat"}')`, f.actor, kind, release)
}

func (f *localScopeFixture) check(ids, wantMembers []string, protected map[string]bool, previous *localScopeData) []localAlbum {
	f.t.Helper()
	current, err := readLocalScopeData(f.t.Context(), f.tx, ids, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	want := slices.Clone(wantMembers)
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(current.entries)); !slices.Equal(got, want) {
		f.t.Fatalf("完整证据发行 = %v，期望 %v", got, want)
	}
	var fileIDs []string
	for _, id := range want {
		for _, track := range previous.entries[id].Tracks {
			fileIDs = append(fileIDs, track.ID)
		}
	}
	slices.Sort(fileIDs)
	if got := slices.Sorted(maps.Keys(current.files)); !slices.Equal(got, fileIDs) {
		f.t.Fatalf("完整读取的曲目文件 = %v，期望 %v", got, fileIDs)
	}
	for _, explicit := range []bool{false, true} {
		before, after := previous.scopes(ids, explicit), current.scopes(ids, explicit)
		if !reflect.DeepEqual(before, after) {
			f.t.Fatalf("explicit=%t 的范围改变\n改前 %+v\n改后 %+v", explicit, before, after)
		}
	}
	scopes := current.scopes(ids, true)
	var members []string
	for _, scope := range scopes {
		if scope.DirectoryKey == "" {
			f.t.Fatal("缺少 DirectoryKey")
		}
		members = append(members, scope.ReleaseIDs...)
		for _, r := range scope.Releases {
			if r.Protected != protected[r.ID] {
				f.t.Fatalf("发行 %s 的保护标记 = %t，期望 %t", r.ID, r.Protected, protected[r.ID])
			}
		}
	}
	slices.Sort(members)
	if !slices.Equal(members, want) {
		f.t.Fatalf("范围成员 = %v，期望 %v", members, want)
	}
	return scopes
}

// directoryPeers 按原目录边界取得完整对照候选。
func (f *localScopeFixture) directoryPeers(ids []string) ([]string, error) {
	return modelStrings(f.tx.QueryContext(f.t.Context(), `WITH audio AS NOT MATERIALIZED (
 SELECT m.release_id,t.source_root_id AS root_id,regexp_replace(COALESCE(t.cue_parent_relative_path,t.relative_path),'(^|/)[^/]*$','') AS dir
 FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.source_status='present'
 ), wanted AS (
 SELECT DISTINCT root_id,CASE WHEN strpos(dir,'/')>0 THEN regexp_replace(dir,'/[^/]+$','') END AS parent,dir
 FROM audio WHERE release_id=ANY($1::uuid[])
 ), peers AS (
 SELECT a.release_id FROM audio a JOIN wanted w ON a.root_id=w.root_id AND md5(a.dir)=md5(w.dir) AND a.dir=w.dir WHERE a.dir<>''
 UNION SELECT a.release_id FROM audio a JOIN (SELECT DISTINCT root_id,parent FROM wanted WHERE parent IS NOT NULL) w
 ON a.root_id=w.root_id AND strpos(a.dir,'/')>0 AND md5(regexp_replace(a.dir,'/[^/]+$',''))=md5(w.parent) AND regexp_replace(a.dir,'/[^/]+$','')=w.parent)
 SELECT e.id::text FROM (SELECT release_id FROM peers UNION SELECT unnest($1::uuid[])) p
 JOIN curation_eligible_releases e ON e.id=p.release_id ORDER BY e.id`, ids))
}

// readAllCandidates 先按旧路径完整加载目录候选与保护标记，再用改前的键从完整证据重建范围。
func (f *localScopeFixture) readAllCandidates(ids []string) *localScopeData {
	f.t.Helper()
	ctx, tx := f.t.Context(), f.tx
	peers, err := f.directoryPeers(ids)
	if err != nil {
		f.t.Fatal(err)
	}
	full, err := catalog.LoadCurationEvidence(ctx, tx, peers)
	if err != nil {
		f.t.Fatal(err)
	}
	files, err := catalog.LoadLocalFiles(ctx, tx, peers)
	if err != nil {
		f.t.Fatal(err)
	}
	rows, err := tx.QueryContext(ctx, `WITH grouped AS (
 SELECT op.target_id AS release_id FROM operations op
 WHERE op.target_type='release' AND op.target_id=ANY($1::uuid[]) AND `+manualGroupingOperation+`
 UNION
 SELECT m.release_id FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN local_model_groupings g ON g.root_id=t.source_root_id AND jsonb_path_query_array(g.assignments,'$[*].path') ? t.relative_path
 JOIN operations op ON op.id=g.operation_id WHERE m.release_id=ANY($1::uuid[]) AND t.source_status='present' AND `+manualGroupingOperation+`
 ) SELECT id::text, EXISTS(SELECT FROM release_merges WHERE source_release_id=r.id OR target_release_id=r.id) OR EXISTS(SELECT FROM operations o WHERE o.target_id=r.id AND o.operation_type IN ('release_merge','release_group_change') AND ((o.origin->>'source') IS DISTINCT FROM 'curation' OR o.origin->>'review_decision'='human') AND NOT EXISTS(SELECT FROM operations undo WHERE undo.reverts_operation_id=o.id)),
 EXISTS(SELECT FROM grouped g WHERE g.release_id=r.id),
 (SELECT jsonb_object_agg(field_key,candidates) FROM release_field_decisions WHERE release_id=r.id AND reason='tied_candidates')
 FROM releases r WHERE id=ANY($1::uuid[]) ORDER BY id`, peers)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	data := &localScopeData{entries: full, files: files}
	for rows.Next() {
		var row localScopeRow
		if err := rows.Scan(&row.id, &row.protected, &row.grouped, &row.conflicts); err != nil {
			f.t.Fatal(err)
		}
		data.rows = append(data.rows, row)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}

	var releases []localRelease
	for _, row := range data.rows {
		e := full[row.id]
		r := makeLocalRelease(e, files)
		r.Artist = e.AlbumArtist
		if r.Artist == "" {
			r.Artist = e.Artist
		}
		if e.Corrected["album_artist"] {
			r.Artist = ""
		}
		releases = append(releases, r)
	}
	seen := make([]bool, len(releases))
	keys := make([][]string, len(releases))
	byKey := map[string][]int{}
	for i, r := range releases {
		keys[i] = previousLocalScopeKeys(r)
		for _, key := range keys[i] {
			byKey[key] = append(byKey[key], i)
		}
	}
	for i := range releases {
		if seen[i] {
			continue
		}
		members := []int{i}
		seen[i] = true
		for n := 0; n < len(members); n++ {
			for _, key := range keys[members[n]] {
				for _, j := range byKey[key] {
					if !seen[j] {
						members = append(members, j)
						seen[j] = true
					}
				}
				delete(byKey, key)
			}
		}
		slices.Sort(members)
		var group []string
		for _, member := range members {
			group = append(group, releases[member].ID)
		}
		data.groups = append(data.groups, group)
	}
	return data
}

func previousLocalScopeKeys(r localRelease) []string {
	if len(r.Tracks) == 0 {
		return nil
	}
	root := r.Tracks[0].Root
	dirs := directoryKeys(r)
	var keys []string
	for _, dir := range dirs {
		if dir != "." {
			keys = append(keys, "dir/"+root+"/"+dir)
		}
	}
	if len(dirs) != 1 || path.Dir(dirs[0]) == "." {
		return keys
	}
	prefix := root + "/" + path.Dir(dirs[0]) + "/"
	for _, t := range r.Tracks {
		tag := t.Observations["album"]
		if !tag.Inferred && tag.Value != "" && tag.Source != "garbled" {
			keys = appendOnce(keys, "album/"+prefix+textnorm.MergeKey(tag.Value))
		}
		if t.Track == 1 && r.Artist != "" && !metadata.IsCompilationPlaceholder(r.Artist) && metadata.FieldAuthenticity("artist", r.Artist, "", false, false) != metadata.Placeholder {
			keys = appendOnce(keys, "artist/"+prefix+textnorm.Text(r.Artist))
		}
	}
	return keys
}
