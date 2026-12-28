package recommend

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback/sonic"
	"github.com/qlqq/roomusic/backend/internal/similar"
)

func TestPostgreSQLDailyMixTasteAndClusters(t *testing.T) {
	ctx := t.Context()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "daily_taste_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	root, group, release, medium, user := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exec(`INSERT INTO library_roots(id,path) VALUES($1,'/synthetic/taste')`, root)
	exec(`INSERT INTO release_groups(id) VALUES($1)`, group)
	exec(`INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind) VALUES($1,$2,'发行','艺人',$3,'album','taste','ordinary_directory')`, release, group, root)
	exec(`INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, medium, release)
	exec(`INSERT INTO users(id,username,password_hash,role) VALUES($1,'taste','synthetic','user')`, user)
	type input struct {
		rating                     int
		favorite, indexed, blocked bool
		weight                     float64
	}
	cases := []input{{5, true, true, false, 4}, {4, false, true, false, 1}, {3, true, true, false, 2}, {1, true, true, true, 2}, {2, true, true, true, 2}, {5, false, false, false, 2}, {3, false, true, false, 0}}
	ids := make([]string, len(cases))
	for i, c := range cases {
		id := uuid.New()
		ids[i] = id
		exec(`INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at) VALUES($1::uuid,$2,$3,'样本','艺人',$4,$1::uuid::text,'present',now())`, id, medium, i+1, root)
		if c.indexed {
			var v sonic.Embedding
			v[i%4] = 1
			data, err := sonic.EncodeEmbedding(v)
			if err != nil {
				t.Fatal(err)
			}
			var tags sonic.Tags
			tags[i%2] = 1
			tagData, err := sonic.EncodeTags(tags)
			if err != nil {
				t.Fatal(err)
			}
			exec(`INSERT INTO track_embeddings(track_id,model,embedding,status,tags_version,tags) VALUES($1,$2,$3,'done',$4,$5)`, id, sonic.Model, data, sonic.TagsVersion, tagData)
		}
		if c.favorite {
			exec(`INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)`, user, id)
		}
		exec(`INSERT INTO rating_tracks(user_id,track_id,rating) VALUES($1,$2,$3)`, user, id, c.rating)
	}
	testsupport.RefreshFieldLayers(t, db, release)
	var idx *similar.Index
	if err := similar.New(catalog.NewStore(db), func() bool { return true }, func(...string) {}, nil).WithRecommendationIndex(ctx, func(current *similar.Index) error {
		idx = current
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	now := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	tracks, err := candidates(ctx, tx, idx, user, now.Format(time.DateOnly), now)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]*candidate{}
	for _, c := range tracks {
		byID[c.ID] = c
	}
	for i, want := range cases {
		c := byID[ids[i]]
		if c == nil || c.blocked != want.blocked || c.indexed != want.indexed || c.weight != want.weight {
			t.Fatalf("输入 %+v，得到 %+v", want, c)
		}
	}
	t.Run("冷启动流派分层", func(t *testing.T) {
		library := newMixLibrary(t, distinctTracks(100, func(i int, track *mixTrack) {
			if i >= 70 {
				track.genre = 1
			}
		}))
		selected, fresh, err := generate(ctx, library.index(), nil, "user", "2026-03-08", 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(selected) != 50 || !slices.Equal(selected, fresh) {
			t.Fatal("冷启动的 50 首应全部标为新歌")
		}
		var smaller int
		for _, id := range selected {
			if slices.Index(library.ids, id) >= 70 {
				smaller++
			}
		}
		if smaller != 25 {
			t.Fatalf("70/30 曲目分两种流派，较小的流派选了 %d 首", smaller)
		}
	})
	t.Run("熟悉与新歌名额", func(t *testing.T) {
		library := newMixLibrary(t, distinctTracks(90, nil))
		idx := library.index()
		listed := make([]*candidate, 40)
		for i := range listed {
			at, _ := idx.Find(library.ids[i])
			listed[i] = &candidate{TrackIdentity: idx.Identity(at), at: at, indexed: true, weight: 1, plays: 3, daysSincePlay: 14}
		}
		selected, fresh, err := generate(ctx, idx, listed, "user", "2026-03-08", 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(selected) != 50 || len(fresh) != 20 {
			t.Fatalf("选曲 %d 首、新歌 %d 首", len(selected), len(fresh))
		}
		for _, id := range fresh {
			if slices.Index(library.ids, id) < 40 {
				t.Fatalf("累计播放三次的歌被选入新歌 %s", id)
			}
		}
	})
	for _, tc := range []struct{ n, k int }{{0, 0}, {1, 1}, {22, 1}, {23, 2}, {62, 2}, {63, 3}, {122, 3}, {123, 4}, {210, 4}} {
		t.Run(fmt.Sprintf("n=%d", tc.n), func(t *testing.T) {
			seeds := make([]*candidate, tc.n)
			for i := range seeds {
				c := *byID[ids[i%4]]
				c.weight = 1
				seeds[i] = &c
			}
			taste, err := tasteSounds(ctx, idx, seeds)
			if err != nil {
				t.Fatal(err)
			}
			centers := cluster(taste)
			if len(centers) != tc.k {
				t.Fatalf("中心数 %d，期望 %d", len(centers), tc.k)
			}
			var total float64
			for _, c := range centers {
				total += c.weight
			}
			if total != float64(min(200, tc.n)) {
				t.Fatalf("前 200 首权重之和 %g", total)
			}
		})
	}
}
