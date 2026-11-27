package maintenance

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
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
