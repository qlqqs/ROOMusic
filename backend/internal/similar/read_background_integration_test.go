package similar

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
)

func TestPostgreSQLSimilarReadVersionAndReload(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "roomusic_similar_version_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	const (
		seed      = "00000000-0000-4000-8000-000000000031"
		original  = "00000000-0000-4000-8000-000000000032"
		alternate = "00000000-0000-4000-8000-000000000033"
		added     = "00000000-0000-4000-8000-000000000034"
	)
	exec(`INSERT INTO library_roots(id,path) VALUES('00000000-0000-4000-8000-000000000001','/synthetic/similar');
 INSERT INTO release_groups(id) SELECT ('00000000-0000-4000-8000-00000000001'||i)::uuid FROM generate_series(1,2) i;
 INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory)
 SELECT ('00000000-0000-4000-8000-00000000002'||i)::uuid,('00000000-0000-4000-8000-00000000001'||least(i,2))::uuid,
 '专辑 '||i,'艺人 '||i,'00000000-0000-4000-8000-000000000001','album-'||i FROM generate_series(1,3) i;
 INSERT INTO media(id,release_id,position)
 SELECT ('00000000-0000-4000-8000-00000000004'||i)::uuid,('00000000-0000-4000-8000-00000000002'||i)::uuid,1 FROM generate_series(1,3) i;
 INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at)
 SELECT ('00000000-0000-4000-8000-00000000003'||i)::uuid,('00000000-0000-4000-8000-00000000004'||least(i,3))::uuid,
 i,'曲目 '||i,'艺人 '||i,'00000000-0000-4000-8000-000000000001'::uuid,'track-'||i||'.flac','present',now()
 FROM generate_series(1,3) i
 UNION ALL SELECT '00000000-0000-4000-8000-000000000034','00000000-0000-4000-8000-000000000041',
 4,'新增曲目','新增艺人','00000000-0000-4000-8000-000000000001','track-4.flac','present',now();
 UPDATE release_groups SET default_release_id='00000000-0000-4000-8000-000000000022' WHERE id='00000000-0000-4000-8000-000000000012'`)
	testsupport.RefreshFieldLayers(t, db)
	vector := func(dimension int) []byte {
		t.Helper()
		var v sonic.Embedding
		v[dimension] = 1
		raw, err := sonic.EncodeEmbedding(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	addVector := func(id string, dimension int) {
		t.Helper()
		exec(`INSERT INTO track_embeddings(track_id,model,status,embedding,analyzed_at)
 VALUES($1,$2,'done',$3,'2026-10-01T00:00:00Z')`, id, sonic.Model, vector(dimension))
	}
	addVector(seed, 0)
	addVector(original, 0)
	addVector(alternate, 0)
	service := New(catalog.NewStore(db), func() bool { return true }, func(...string) {}, func() float64 { return 0 })
	query := func(ctx context.Context) []string {
		t.Helper()
		got, err := service.WeightedTracks(ctx, []WeightedTrack{{ID: seed, Weight: 1}}, []string{seed}, 10)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// 已有索引时查询不等待刷新，先换上最新索引再核对。
	wantMembers := func(want ...string) {
		t.Helper()
		if err := service.Refresh(ctx); err != nil {
			t.Fatal(err)
		}
		selected := query(ctx)
		slices.Sort(selected)
		expected := slices.Clone(want[1:])
		slices.Sort(expected)
		if !slices.Equal(selected, expected) {
			t.Fatalf("相似结果 %v，期望 %v", selected, expected)
		}
		index := service.index.Load()
		if index.Len() != len(want) {
			t.Fatalf("索引成员数 %d，期望 %v", index.Len(), want)
		}
		for _, id := range want {
			if _, ok := index.Find(id); !ok {
				t.Errorf("索引缺少 %s", id)
			}
		}
	}
	wantMembers(seed, original)
	initial := service.index.Load()
	holder, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	if _, err := holder.ExecContext(ctx, `LOCK TABLE releases,release_groups,media,tracks,library_roots,
 catalog_field_layers,artist_effective_credits,track_embeddings IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	limited, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	query(limited)
	if err := service.Refresh(limited); err != nil {
		t.Fatal(err)
	}
	if service.index.Load() != initial {
		t.Fatal("无写入时重建了索引")
	}
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}

	addVector(added, 0)
	wantMembers(seed, original, added)
	if result := query(ctx); !slices.Equal(result, []string{original, added}) {
		t.Fatalf("重析前相似分数相同时应按 ID 排序：%v", result)
	}
	stored := func(id string) (version, *record) {
		t.Helper()
		index := service.index.Load()
		at, ok := index.Find(id)
		if !ok {
			t.Fatalf("索引缺少 %s", id)
		}
		return index.versions[at], index.delta[index.loc[at]&^inMemory]
	}
	before, beforeRecord := stored(original)
	_, unchanged := stored(seed)
	exec(`UPDATE track_embeddings SET embedding=$2 WHERE track_id=$1`, original, vector(1))
	wantMembers(seed, original, added)
	after, afterRecord := stored(original)
	if _, seedRecord := stored(seed); seedRecord != unchanged {
		t.Fatal("只重析一首时重新装载了种子向量")
	}
	if before.analyzedAt != after.analyzedAt || before.row == after.row || beforeRecord.vector == afterRecord.vector {
		t.Fatal("同一分析时间的向量重写未替换已有向量")
	}
	if result := query(ctx); !slices.Equal(result, []string{added, original}) {
		t.Fatalf("同时间重析后相似排序未更新：%v", result)
	}
	exec(`DELETE FROM tracks WHERE id=$1`, added)
	wantMembers(seed, original)
	exec(`UPDATE release_groups SET default_release_id='00000000-0000-4000-8000-000000000023'
 WHERE id='00000000-0000-4000-8000-000000000012'`)
	wantMembers(seed, alternate)
}
