package maintenance

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLSearchLooseBackfill(t *testing.T) {
	f := newFixture(t, 1)
	f.exec(`UPDATE releases SET title='AC/DC',artist='ac/dc',album_artist='ac/dc' WHERE id=$1::uuid`, f.release)
	f.run()
	previous, previousArtists := f.state(), f.artistState()
	keysBefore := f.count(`SELECT count(*) FROM artist_name_keys`)
	if !previous.Ready() || !previousArtists.Ready() || keysBefore == 0 {
		t.Fatal("升级前夹具未完成发布或缺少名字键")
	}
	// 模拟旧版本已发布的投影：只有去标点派生缺失，不修改身份键或规范化版本。
	f.exec(`UPDATE catalog_search_values SET loose_value=NULL,loose_grams=NULL`)
	f.exec(`UPDATE artist_search_names SET loose_value=NULL,loose_grams=NULL`)
	f.exec(`UPDATE catalog_projection_state SET search_projection_version=search_projection_version-1,
 published_search_projection_version=published_search_projection_version-1 WHERE capability IN ('search','artists')`)
	if err := Initialize(f.ctx, f.db); err != nil {
		t.Fatal(err)
	}
	current, currentArtists := f.state(), f.artistState()
	if current.Ready() || currentArtists.Ready() || current.TargetGeneration != previous.TargetGeneration+1 ||
		currentArtists.TargetGeneration != previousArtists.TargetGeneration+1 {
		t.Fatalf("版本升级未隔离旧投影：search=%+v artists=%+v", current, currentArtists)
	}
	store := catalog.NewStore(f.db)
	before, err := store.Search(f.ctx, catalog.SearchParams{Type: "albums", Query: "acdc", Page: 1, PageSize: 50})
	if err != nil || before.CatalogState.SearchMode != "legacy" || before.Pagination.Total != 0 {
		t.Fatalf("发布前应走旧路径且不忽略标点：%+v %v", before, err)
	}
	f.run()
	if !f.state().Ready() || !f.artistState().Ready() || f.count(`SELECT count(*) FROM catalog_projection_work WHERE NOT completed`) != 0 {
		t.Fatal("后台回填未完成发布")
	}
	if f.count(`SELECT count(*) FROM catalog_search_values WHERE release_id=$1::uuid AND field='release_title'
 AND loose_value='acdc' AND loose_grams IS NOT NULL AND projection_generation=$2`, f.release, current.TargetGeneration) != 1 ||
		f.count(`SELECT count(*) FROM artist_search_names WHERE original_value='ac/dc' AND loose_value='acdc'
 AND loose_grams IS NOT NULL AND projection_generation=$1`, currentArtists.TargetGeneration) == 0 {
		t.Fatal("搜索或艺人回填未写入当前代次的去标点键")
	}
	after, err := store.Search(f.ctx, catalog.SearchParams{Type: "albums", Query: "acdc", Page: 1, PageSize: 50})
	if err != nil {
		t.Fatal(err)
	}
	items := after.Items.([]catalog.SearchAlbumItem)
	if after.CatalogState.SearchMode != "normalized" || after.Pagination.Total != 1 || len(items) != 1 ||
		items[0].MatchedReleaseID != f.release || items[0].Match.Original != "AC/DC" || items[0].Match.Kind != "exact" {
		t.Fatalf("发布后 acdc 未命中 AC/DC：%+v", after)
	}
	if keysAfter := f.count(`SELECT count(*) FROM artist_name_keys`); keysAfter != keysBefore {
		t.Fatalf("回填改变了名字键数量：before=%d after=%d", keysBefore, keysAfter)
	}
	if f.count(`SELECT count(*) FROM catalog_projection_state WHERE capability IN ('search','artists')
 AND textnorm_version=$1 AND published_textnorm_version=$1`, textnorm.Version) != 2 {
		t.Fatal("去标点回填不得升级 textnorm.Version")
	}
}

func TestPostgreSQLSearchPunctuationVariantsAfterRebuild(t *testing.T) {
	f := newFixture(t, 0)
	const earth, compactEarth = "Earth, Wind & Fire", "Earth,Wind&Fire"
	const guns, curlyGuns, modifierGuns = "Guns N' Roses", "Guns N’ Roses", "Guns Nʼ Roses"
	const dont, spider, slash, dots = "Don't Stop", "Spider-Man", "AC/DC", "S.H.E"
	add := func(title, artist string, number any) {
		t.Helper()
		release, medium := uuid.New(), uuid.New()
		f.emptyRelease(release)
		f.exec(`UPDATE releases SET title=$2,artist=$3,album_artist=$3,catalog_number=$4 WHERE id=$1`, release, title, artist, number)
		f.exec(`INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, medium, release)
		f.exec(`INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at,source_kind)
 VALUES(gen_random_uuid(),$1,1,$2,$3,$4,$5,'present',now(),'physical')`, medium, title, artist, f.root, release+".flac")
	}
	for _, title := range []string{spider, guns, curlyGuns, modifierGuns, compactEarth, slash, dots, "ZX 12"} {
		add(title, "", nil)
	}
	add(dont, dont, nil)
	add(earth, earth, nil)
	add("合成编号发行", "", "ZX.12")
	f.run()
	previous, previousArtists := f.state(), f.artistState()

	// 模拟旧版本未保存删除式搜索键，检索结果必须由生产后台重建后恢复。
	f.exec(`UPDATE catalog_search_values SET compact_value=NULL,compact_grams=NULL`)
	f.exec(`UPDATE artist_search_names SET compact_value=NULL,compact_grams=NULL`)
	f.exec(`UPDATE catalog_projection_state SET search_projection_version=search_projection_version-1,
 published_search_projection_version=published_search_projection_version-1 WHERE capability IN ('search','artists')`)
	if err := Initialize(f.ctx, f.db); err != nil {
		t.Fatal(err)
	}
	f.run()
	if search, artists := f.state(), f.artistState(); !search.Ready() || !artists.Ready() ||
		search.PublishedGeneration != previous.PublishedGeneration+1 || artists.PublishedGeneration != previousArtists.PublishedGeneration+1 {
		t.Fatalf("搜索或艺人投影未发布新代次：search=%+v artists=%+v", search, artists)
	}

	store := catalog.NewStore(f.db)
	check := func(t *testing.T, query, kind string, want []string) {
		t.Helper()
		result, err := store.Search(f.ctx, catalog.SearchParams{Type: kind, Query: query, Page: 1, PageSize: 20})
		if err != nil || result.CatalogState.SearchMode != "normalized" || result.Pagination.Total != int64(len(want)) ||
			result.Pagination.TotalRelation != "eq" || result.Pagination.HasMore {
			t.Fatalf("%s 搜索 %q = %+v，期望 %d 条，错误 %v", kind, query, result, len(want), err)
		}
		var originals []string
		addMatch := func(match catalog.SearchMatch) {
			if match.Kind != "exact" || (match.Original == "ZX.12" && match.Field != "catalog_number") {
				t.Errorf("%s 搜索 %q 的命中说明 = %+v", kind, query, match)
			}
			originals = append(originals, match.Original)
		}
		switch items := result.Items.(type) {
		case []catalog.SearchAlbumItem:
			for _, item := range items {
				addMatch(item.Match)
			}
		case []catalog.SearchTrackItem:
			for _, item := range items {
				addMatch(item.Match)
			}
		case []catalog.SearchArtistItem:
			for _, item := range items {
				addMatch(item.Match)
			}
		}
		slices.Sort(originals)
		expected := slices.Clone(want)
		slices.Sort(expected)
		if !slices.Equal(originals, expected) {
			t.Errorf("%s 搜索 %q 命中 %q，期望 %q", kind, query, originals, expected)
		}
	}
	for _, tc := range []struct{ queries, originals []string }{
		{[]string{"dont stop", "don't stop", "don t stop"}, []string{dont}},
		{[]string{"spiderman", "spider man", "spider-man"}, []string{spider}},
		{[]string{"guns n roses", "guns n' roses", "guns nʼ roses"}, []string{guns, curlyGuns, modifierGuns}},
		{[]string{"earth wind fire"}, []string{earth, compactEarth}},
		{[]string{"acdc", "ac/dc"}, []string{slash}},
		{[]string{"she"}, []string{dots}},
		{[]string{"zx&12"}, []string{"ZX 12", "ZX.12"}},
	} {
		for _, query := range tc.queries {
			t.Run(query, func(t *testing.T) {
				check(t, query, "albums", tc.originals)
				check(t, query, "tracks", tc.originals)
			})
		}
	}
	for _, query := range []string{"dont stop", "don't stop", "don t stop"} {
		check(t, query, "artists", []string{dont})
	}
	check(t, "earth wind fire", "artists", []string{earth})
}

func TestPostgreSQLArtistPunctuationUpgradeConvergesAutomaticKeysAndKeepsBinding(t *testing.T) {
	f := newFixture(t, 4)
	f.run()
	f.exec(`UPDATE releases SET artist='',album_artist='' WHERE id=$1`, f.release)
	f.exec(`UPDATE tracks SET source_status='present',artist=CASE position WHEN 1 THEN '(CV. X)'
 WHEN 2 THEN '(CV.X)' WHEN 3 THEN 'Mr. Children' ELSE 'Mr.Children' END WHERE medium_id=$1`, f.medium)

	seedLegacyKey := func(key, spelling string) (string, string) {
		t.Helper()
		artistID, keyID := uuid.New(), uuid.New()
		f.exec(`INSERT INTO artists(id,initial_name) VALUES($1,$2)`, artistID, spelling)
		f.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
 VALUES($1,1,$2,sha256(convert_to($2,'UTF8')),$3)`, keyID, key, artistID)
		f.exec(`INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin)
 VALUES(gen_random_uuid(),$1,$2,sha256(convert_to($2,'UTF8')),'scan')`, keyID, spelling)
		return artistID, keyID
	}
	spacedCV, _ := seedLegacyKey("(cv. x)", "(CV. X)")
	compactCV, _ := seedLegacyKey("(cv.x)", "(CV.X)")
	_, boundKey := seedLegacyKey("mr. children", "Mr. Children")
	seedLegacyKey("mr.children", "Mr.Children")
	manualArtist, actor, operation := uuid.New(), uuid.New(), uuid.New()
	f.exec(`INSERT INTO artists(id,initial_name) VALUES($1,'Synthetic Artist')`, manualArtist)
	f.exec(`INSERT INTO users(id,username,password_hash) VALUES($1,'synthetic','test-only')`, actor)
	f.exec(`INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
 VALUES($1,$2,'artist_merge','artist',$3,$4,'test',1,2,'{}','{}','{}','test')`, operation, actor, manualArtist, uuid.New())
	f.exec(`INSERT INTO artist_name_bindings(key_id,artist_id,operation_id) VALUES($1,$2,$3)`, boundKey, manualArtist, operation)
	f.exec(`UPDATE catalog_projection_state SET textnorm_version=1,published_textnorm_version=1 WHERE capability IN ('search','artists')`)

	if err := Initialize(f.ctx, f.db); err != nil {
		t.Fatal(err)
	}
	f.run()
	if state := f.artistState(); !state.Ready() || state.PublishedTextnormVersion != 2 {
		t.Fatalf("艺人投影应发布规范化版本 2：%+v", state)
	}
	for position, want := range []string{compactCV, compactCV, manualArtist, manualArtist} {
		var got string
		if err := f.db.QueryRowContext(f.ctx, `SELECT c.artist_id::text FROM tracks t
 JOIN artist_effective_credits c ON c.track_id=t.id AND c.role='track_artist'
 WHERE t.medium_id=$1 AND t.position=$2`, f.medium, position+1).Scan(&got); err != nil || got != want {
			t.Errorf("第 %d 首曲目的艺人 ID = %q，期望 %q，错误 %v", position+1, got, want, err)
		}
	}
	if f.count(`SELECT count(*) FROM artist_overrides WHERE artist_id=$1 AND redirect_artist_id=$2`, spacedCV, compactCV) != 1 {
		t.Error("旧自动身份应能重定向到归一后的身份")
	}
	if f.count(`SELECT count(*) FROM artist_name_bindings WHERE key_id=$1 AND artist_id=$2 AND operation_id=$3`, boundKey, manualArtist, operation) != 1 {
		t.Error("应保留原人工绑定及其操作 ID")
	}
}

func TestPostgreSQLArtistPunctuationRebuildPreservesAliasAndNegativePair(t *testing.T) {
	f := newFixture(t, 2)
	spaced, compact, aliasSource := uuid.New(), uuid.New(), uuid.New()
	f.exec(`INSERT INTO artists(id,initial_name) VALUES($1,'Canvas, North'),($2,'Canvas North'),($3,'历史合并身份')`, spaced, compact, aliasSource)
	const manualAlias = "Harbor , West"
	f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id,display_name) VALUES($1,$2,$3)`, aliasSource, compact, manualAlias)
	f.run()
	previous := f.artistState()

	// 旧否定对保存在名字比对键空间。其两端来自已投影的名字，和待收敛的历史写法不同。
	f.exec(`INSERT INTO curation_artist_negative_pairs(name_low,name_high,reason,model)
 VALUES('canvas north','canvasnorth','合成测试中为不同身份','synthetic')`)
	for _, tc := range []struct{ id, spelling, key string }{
		{spaced, "Archive. Set", "archive. set"},
		{compact, "Archive.Set", "archive.set"},
	} {
		keyID := uuid.New()
		f.exec(`INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
 VALUES($1,1,$2,sha256(convert_to($2,'UTF8')),$3)`, keyID, tc.key, tc.id)
		f.exec(`INSERT INTO artist_names(id,key_id,spelling,spelling_hash,origin)
 VALUES(gen_random_uuid(),$1,$2,sha256(convert_to($2,'UTF8')),'scan')`, keyID, tc.spelling)
	}
	f.exec(`UPDATE tracks SET source_status='present',artist=CASE position WHEN 1 THEN 'Archive. Set' ELSE 'Archive.Set' END WHERE medium_id=$1`, f.medium)
	f.exec(`UPDATE catalog_projection_state SET textnorm_version=1,published_textnorm_version=1,
 search_projection_version=search_projection_version-1,published_search_projection_version=published_search_projection_version-1
 WHERE capability='artists'`)
	if err := Initialize(f.ctx, f.db); err != nil {
		t.Fatal(err)
	}
	f.run()
	state := f.artistState()
	if !state.Ready() || state.PublishedGeneration != previous.PublishedGeneration+1 {
		t.Fatalf("艺人搜索投影未重建：旧状态 %+v，新状态 %+v", previous, state)
	}
	for position, want := range []string{spaced, compact} {
		var got string
		err := f.db.QueryRowContext(f.ctx, `SELECT c.artist_id::text FROM tracks t
 JOIN artist_effective_credits c ON c.track_id=t.id AND c.role='track_artist'
 WHERE t.medium_id=$1 AND t.position=$2`, f.medium, position+1).Scan(&got)
		if err != nil || got != want {
			t.Errorf("第 %d 首曲目的艺人 ID = %q，期望保留 %q，错误 %v", position+1, got, want, err)
		}
	}
	if f.count(`SELECT count(*) FROM artist_search_names WHERE artist_id=$1 AND source_artist_id=$2
 AND original_value=$3 AND projection_generation=$4`, compact, aliasSource, manualAlias, state.PublishedGeneration) != 1 {
		t.Fatal("新代次缺少合并来源的人工别名")
	}
	tx, err := f.db.BeginTx(f.ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := catalog.AcquireArtistWriteGate(f.ctx, tx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		raw   string
		known bool
	}{{"Harbor, West", true}, {"Harbor,West", true}, {"Harbor West", false}} {
		if got, err := artistgraph.KnownNames(f.ctx, tx, []string{tc.raw}); err != nil || got[tc.raw] != tc.known {
			t.Errorf("已知名字 %q = %v，期望 %v，错误 %v", tc.raw, got[tc.raw], tc.known, err)
		}
	}
}
