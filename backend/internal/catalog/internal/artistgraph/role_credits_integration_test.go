package artistgraph_test

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLArtistGraphRoleCreditSplits(t *testing.T) {
	f := newGraphReviewFixture(t)
	const albumName = "Simon & Garfunkel"
	const trackName = "合成曲甲/合成曲乙"
	const oldRole = "合成旧甲 & 合成旧乙"
	const newRole = "合成甲, 合成乙＆合成丙"
	sourceRelease, sourceGroup, sourceMedium := uuid.New(), uuid.New(), uuid.New()
	f.exec(`INSERT INTO release_groups(id) VALUES($1)`, sourceGroup)
	f.exec(`INSERT INTO releases(id,group_id,title,artist,album_artist,source_root_id,candidate_kind,candidate_anchor)
 VALUES($1::uuid,$2,'合成主署名发行','',$3,$4,'ordinary_directory',$1::text)`,
		sourceRelease, sourceGroup, albumName+" / "+oldRole+" / 合成专辑艺人", f.root)
	f.exec(`INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, sourceMedium, sourceRelease)
	sourceTrack := f.track(trackName+" / 合成曲丙", "present")
	f.exec(`UPDATE tracks SET medium_id=$2 WHERE id=$1`, sourceTrack, sourceMedium)
	if err := artistgraph.Refresh(f.ctx, f.tx, []string{sourceRelease}); err != nil {
		t.Fatal(err)
	}

	targetTrack := f.track("合成演唱", "present")
	f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES
 ($1,'composer',$2,1),($1,'performer',$3,2),($1,'arranger',$4,3),($1,'producer',$5,4)`,
		targetTrack, albumName, trackName, oldRole, newRole)
	f.refresh()
	const trackNames = `SELECT coalesce(string_agg(n.spelling,' | ' ORDER BY e.position,n.spelling),'')
 FROM artist_effective_credits e JOIN artist_names n ON n.id=e.name_id
 WHERE e.track_id=$1 AND e.role=$2`
	for _, tc := range []struct{ track, role, want string }{
		{targetTrack, "composer", albumName},
		{targetTrack, "performer", trackName},
		{targetTrack, "arranger", oldRole},
		{targetTrack, "producer", "合成甲 | 合成乙 | 合成丙"},
		{sourceTrack, "track_artist", trackName + " | 合成曲丙"},
	} {
		if got := f.text(trackNames, tc.track, tc.role); got != tc.want {
			t.Errorf("%s 署名 = %q，期望 %q", tc.role, got, tc.want)
		}
	}
	if got := f.text(`SELECT string_agg(n.spelling,' | ' ORDER BY e.position,n.spelling)
 FROM artist_effective_credits e JOIN artist_names n ON n.id=e.name_id
 WHERE e.release_id=$1 AND e.role='album_artist'`, sourceRelease); got != albumName+" | "+oldRole+" | 合成专辑艺人" {
		t.Errorf("专辑艺人署名 = %q", got)
	}

	// 先移除旧整串的主署名依据，保留目标发行上已经投影的整串角色署名。
	oldArtist := f.text(`SELECT artist_id::text FROM artist_effective_credits WHERE track_id=$1 AND role='arranger'`, targetTrack)
	f.exec(`UPDATE releases SET album_artist=$2 WHERE id=$1`, sourceRelease, albumName+" / 合成专辑艺人")
	if err := artistgraph.Refresh(f.ctx, f.tx, []string{sourceRelease}); err != nil {
		t.Fatal(err)
	}
	if got := f.text(`SELECT string_agg(role,',' ORDER BY role) FROM artist_effective_credits WHERE artist_id=$1`, oldArtist); got != "arranger" {
		t.Fatalf("旧整串的现有署名应只剩编曲，实际 %q", got)
	}
	f.refresh()
	if got := f.text(trackNames, targetTrack, "arranger"); got != "合成旧甲 | 合成旧乙" {
		t.Errorf("只作角色署名的整串应拆开，实际 %q", got)
	}
	if n := f.count(`SELECT count(*) FROM artist_effective_credits WHERE artist_id=$1`, oldArtist); n != 0 {
		t.Errorf("旧整串艺人仍有 %d 条有效关联", n)
	}
	f.exec(`UPDATE catalog_projection_state SET status='ready',manifest_sealed=true,published_generation=target_generation,
 published_textnorm_version=textnorm_version,published_search_projection_version=search_projection_version WHERE capability='artists'`)
	if err := f.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	page, err := catalog.NewStore(f.db).ListArtists(f.ctx, catalog.ArtistListParams{Role: "arranger", Page: 1, PageSize: 20})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, artist := range page.Items {
		names = append(names, artist.Name)
		if artist.ID == oldArtist {
			t.Errorf("旧整串艺人仍出现在编曲艺人列表：%+v", artist)
		}
	}
	slices.Sort(names)
	if want := []string{"合成旧乙", "合成旧甲"}; !slices.Equal(names, want) {
		t.Errorf("可见编曲艺人 = %q，期望 %q", names, want)
	}
}
