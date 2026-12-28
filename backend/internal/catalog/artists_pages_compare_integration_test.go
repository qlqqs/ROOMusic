package catalog

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
)

func newArtistPagesFixture(t *testing.T) (*placementFixture, []string) {
	t.Helper()
	f := newPlacementFixture(t)
	names := []string{"作曲家", "演奏者", "普通艺人"}
	titles := []string{"B 协奏曲", "a 小品", "B 协奏曲", "100% 精选", "合成_专辑", "Z"}
	var first placementRelease
	for i := range 14 {
		r := f.release(titles[i%len(titles)])
		f.exec(`UPDATE releases SET artist=$2,album_artist=$2 WHERE id=$1`, r.releaseID, names[i%3])
		if i == 0 {
			first = r
		} else if i == 7 || i == 8 {
			// 同组的多个版本只算一张，代表版与署名版可能不同。
			f.exec(`UPDATE releases SET group_id=$1 WHERE id=$2`, first.groupID, r.releaseID)
		}
		for j := range 1 + i%3 {
			status := "present"
			if i == 13 || i%5 == 4 && j == 0 {
				status = "missing"
			}
			track := f.track(r, fmt.Sprintf("第 %d 曲", j), status, 180)
			f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1`, track, names[(i+j)%3])
			f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES($1,'composer','作曲家',1),($1,'performer',$2,1)`, track, names[(i+1)%3])
			if j == 0 {
				f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES($1,'conductor',$2,1)`, track, names[i%3])
			}
		}
	}
	publishArtistReadFixture(t, f)
	var ids []string
	for _, name := range names {
		ids = append(ids, findArtistReadFixture(t, f, name))
	}
	return f, ids
}

// expectArtistPageStatements 核对参与集展开的次数：有内容的页和第一页一次，越过末页另加一次计数。
func expectArtistPageStatements(t *testing.T, name string, trace *queryTrace, part string, page, items int) {
	t.Helper()
	want := 1
	if page > 1 && items == 0 {
		want = 2
	}
	if got := len(trace.matching(part)); got != want {
		t.Errorf("%s：参与集展开 %d 次，期望 %d 次", name, got, want)
	}
}

// 参照是改前的写法：先单独计数，再取一页。
func TestPostgreSQLArtistAlbumPagesMatchSeparateCount(t *testing.T) {
	f, artists := newArtistPagesFixture(t)
	s, trace := newTracedStore(t, f)
	ctx := t.Context()
	const size = 3
	totals := map[string]int64{}
	for _, artist := range artists {
		for _, participation := range []string{"", "any", "appears_on"} {
			for _, query := range []string{"", "协奏", "%", "_", "无匹配"} {
				prefix, rolesSQL := artistAlbumsSQL(participation)
				args := []any{[]string{artist}, searchindex.EscapeLike(query)}
				var total int64
				if err := f.database.QueryRowContext(ctx, prefix+` SELECT count(*) FROM selected`, args...).Scan(&total); err != nil {
					t.Fatal(err)
				}
				totals[participation+"/"+query] += total
				last := int(total+size-1) / size
				for page := 1; page <= last+2; page++ {
					name := fmt.Sprintf("艺人 %s 参与 %q 筛选 %q 第 %d 页", artist, participation, query, page)
					rows, err := f.database.QueryContext(ctx, prefix+`
 SELECT c.group_id::text,c.credited_release_id::text,`+rolesSQL+` FROM selected c
 ORDER BY catalog_list_sort_key(c.title) COLLATE "C",c.group_id LIMIT $3 OFFSET $4`, append(args, size, (page-1)*size)...)
					if err != nil {
						t.Fatal(err)
					}
					type album struct {
						group, release string
						roles          []string
					}
					want, got := []album{}, []album{}
					for rows.Next() {
						var item album
						var roles []byte
						if err := rows.Scan(&item.group, &item.release, &roles); err != nil {
							t.Fatal(err)
						}
						if err := json.Unmarshal(roles, &item.roles); err != nil {
							t.Fatal(err)
						}
						want = append(want, item)
					}
					if err := rows.Err(); err != nil {
						t.Fatal(err)
					}
					rows.Close()
					trace.reset()
					result, err := s.ListArtistAlbums(ctx, artist, page, size, ArtistAlbumOptions{Participation: participation, Query: query})
					if err != nil {
						t.Fatalf("%s：%v", name, err)
					}
					for _, item := range result.Items {
						got = append(got, album{item.Group.ID, item.CreditedReleaseID, item.Roles})
					}
					if result.Pagination.Total != total || result.Items == nil || !reflect.DeepEqual(got, want) {
						t.Errorf("%s：总数 %d，期望 %d\n得到 %v\n期望 %v", name, result.Pagination.Total, total, got, want)
					}
					expectArtistPageStatements(t, name, trace, "selected AS (", page, len(want))
				}
			}
		}
	}
	for _, key := range []string{"/", "any/", "appears_on/", "any/协奏", "any/%", "any/_"} {
		if totals[key] == 0 {
			t.Errorf("夹具没有覆盖 %s", key)
		}
	}
	if totals["any/"] <= totals["/"] || totals["any/协奏"] >= totals["any/"] {
		t.Errorf("夹具不能区分参与类型和筛选：%v", totals)
	}
}

func TestPostgreSQLArtistTrackPagesMatchSeparateCount(t *testing.T) {
	f, artists := newArtistPagesFixture(t)
	s, trace := newTracedStore(t, f)
	ctx := t.Context()
	const size = 4
	prefix := `WITH candidates AS MATERIALIZED (SELECT DISTINCT track_id FROM artist_effective_credits WHERE artist_id=$1::uuid AND role=$2 AND track_id IS NOT NULL)`
	for _, role := range []string{"track_artist", "composer", "conductor", "performer", "producer"} {
		var covered int64
		for _, artist := range artists {
			var total int64
			if err := f.database.QueryRowContext(ctx, prefix+` SELECT count(*) FROM candidates`, artist, role).Scan(&total); err != nil {
				t.Fatal(err)
			}
			covered += total
			last := int(total+size-1) / size
			for page := 1; page <= last+2; page++ {
				name := fmt.Sprintf("艺人 %s 角色 %s 第 %d 页", artist, role, page)
				want, err := f.store.artistIDs(ctx, prefix+` SELECT c.track_id::text FROM candidates c `+artistTrackOrderingJoins+` ORDER BY `+artistTrackOrder+` LIMIT $3 OFFSET $4`, artist, role, size, (page-1)*size)
				if err != nil {
					t.Fatal(err)
				}
				trace.reset()
				result, err := s.ListArtistTracks(ctx, artist, role, page, size)
				if err != nil {
					t.Fatalf("%s：%v", name, err)
				}
				if got := libraryTrackSummaryIDs(result.Items); result.Pagination.Total != total || result.Items == nil || !slices.Equal(got, want) {
					t.Errorf("%s：总数 %d，期望 %d\n得到 %v\n期望 %v", name, result.Pagination.Total, total, got, want)
				}
				expectArtistPageStatements(t, name, trace, "candidates AS MATERIALIZED", page, len(want))
			}
		}
		if (covered == 0) != (role == "producer") {
			t.Errorf("夹具里角色 %s 共有 %d 首", role, covered)
		}
	}
}
