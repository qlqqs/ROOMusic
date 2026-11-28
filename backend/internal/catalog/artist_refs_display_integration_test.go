package catalog

import (
	"context"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func refreshArtistDisplayFixtureFields(t *testing.T, f *placementFixture, ids ...string) {
	t.Helper()
	tx, err := f.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := fieldlayers.RefreshReleases(t.Context(), tx, ids); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestPostgreSQLArtistSummaryConsistentOnAlbumSurfaces(t *testing.T) {
	ctx := context.Background()
	f := newPlacementFixture(t)
	r := f.release("Synthetic Duet")
	f.track(r, "Synthetic Single", "present", 100)
	f.exec(`UPDATE releases SET artist='A;A Live;B',album_artist='A、A Live、B' WHERE id=$1`, r.releaseID)
	refreshArtistDisplayFixtureFields(t, f, r.releaseID)
	publishArtistReadFixture(t, f)
	lead := findArtistReadFixture(t, f, "a")
	alias := findArtistReadFixture(t, f, "a live")
	f.exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`, alias, lead)
	publishArtistReadFixture(t, f)

	listed, err := f.store.ListReleaseGroups(ctx, ListParams{Page: 1, PageSize: 10})
	if err != nil || len(listed.Items) != 1 {
		t.Fatalf("专辑列表应返回一张专辑：%+v，错误 %v", listed, err)
	}
	recent, err := f.store.ListRecentlyAddedReleaseGroups(ctx)
	if err != nil || len(recent) != 1 {
		t.Fatalf("概览应返回一张新加入的专辑：%+v，错误 %v", recent, err)
	}
	search, err := f.store.Search(ctx, SearchParams{Type: "albums", Query: "Synthetic Duet", Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	items, ok := search.Items.([]SearchAlbumItem)
	if !ok || len(items) != 1 {
		t.Fatalf("搜索应命中一张专辑：%+v", search)
	}
	detail, err := f.store.LoadReleaseSummary(ctx, r.releaseID)
	if err != nil {
		t.Fatal(err)
	}
	browse, err := f.store.LoadBrowseAlbums(ctx, []string{r.groupID})
	if err != nil || len(browse) != 1 {
		t.Fatalf("Subsonic 浏览应返回一张专辑：%+v，错误 %v", browse, err)
	}
	for surface, got := range map[string]ReleaseSummary{
		"列表": listed.Items[0].Representative, "概览": recent[0].Representative,
		"搜索": items[0].Group.Representative, "详情": detail, "Subsonic": browse[0].Representative,
	} {
		t.Run(surface, func(t *testing.T) {
			if got.ID != r.releaseID || got.Artist != "A / B" || got.AlbumArtist == nil || *got.AlbumArtist != "A / B" {
				t.Fatalf("发行及专辑艺人均应为 A / B：%+v", got)
			}
			for _, refs := range [][]ArtistRef{got.ArtistRefs, got.AlbumArtistRefs} {
				names := make([]string, 0, len(refs))
				for _, ref := range refs {
					names = append(names, ref.Name)
				}
				if !slices.Equal(names, []string{"A", "B"}) {
					t.Errorf("链接顺序应与艺人文字一致：%v", names)
				}
			}
		})
	}
}

const (
	artistDisplayAlias   = "Synthetic Alias"
	artistDisplayPrimary = "Synthetic/Artist"
)

func publishMergedArtistDisplayFixture(t *testing.T, f *placementFixture, aliases ...string) string {
	t.Helper()
	publishArtistReadFixture(t, f)
	target := uuid.New()
	f.exec(`INSERT INTO artists(id,initial_name) VALUES($1::uuid,$2)`, target, artistDisplayPrimary)
	f.exec(`INSERT INTO artist_overrides(artist_id,display_name) VALUES($1::uuid,$2)`, target, artistDisplayPrimary)
	result, err := f.database.Exec(`INSERT INTO artist_overrides(artist_id,redirect_artist_id)
 SELECT DISTINCT k.initial_artist_id,$1::uuid
 FROM artist_names n JOIN artist_name_keys k ON k.id=n.key_id
 WHERE n.spelling=ANY($2::text[])`, target, aliases)
	if err != nil {
		t.Fatal(err)
	}
	if merged, err := result.RowsAffected(); err != nil || merged != int64(len(aliases)) {
		t.Fatalf("合并了 %d 个来源身份，预期 %d 个，错误 %v", merged, len(aliases), err)
	}
	publishArtistReadFixture(t, f)
	return target
}

func TestPostgreSQLArtistRefsReleaseDisplayBySource(t *testing.T) {
	const secondAlias = "Other Alias"
	ctx := context.Background()
	f := newEffectiveFixture(t)
	cases := []struct {
		name, scanName, artistSource, albumSource, layer string
	}{
		{"Folder", artistDisplayAlias, "folder", "folder", "scan"},
		{"Tag", artistDisplayAlias, "flac_vorbis_comment", "flac_vorbis_comment", "scan"},
		{"TagDistribution", artistDisplayAlias, "artist_distribution", "artist_distribution", "scan"},
		{"DistinctFieldSources", artistDisplayAlias, "flac_vorbis_comment", "folder", "scan"},
		{"Correction", artistDisplayAlias, "folder", "folder", "correction"},
		{"Auto", artistDisplayAlias, "folder", "folder", "auto"},
		{"MergedPathAliases", artistDisplayAlias + " / " + secondAlias, "folder", "folder", "scan"},
	}
	releases := make(map[string]string)
	tracks := make([]string, 0, len(cases))
	for _, tc := range cases {
		r := f.release(tc.name)
		releases[tc.name] = r.releaseID
		tracks = append(tracks, f.track(r, "曲目", "present", 100))
		f.exec(`UPDATE releases SET artist=$2,album_artist=$2 WHERE id=$1::uuid`, r.releaseID, tc.scanName)
		f.exec(`INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id)
 VALUES($1::uuid,'artist',to_jsonb($2::text),$3,'high','auto_apply','test_v1'),
 ($1::uuid,'album_artist',to_jsonb($2::text),$4,'high','auto_apply','test_v1')`, r.releaseID, tc.scanName, tc.artistSource, tc.albumSource)
		f.exec(`INSERT INTO release_credits(release_id,role,name,position) VALUES($1::uuid,'album_artist',$2,1)`, r.releaseID, tc.scanName)
		// 用同一写法覆盖扫描值，验证有效署名层决定显示方式。
		switch tc.layer {
		case "correction":
			f.correct(r.releaseID, "album_artist", artistDisplayAlias)
		case "auto":
			f.exec(`WITH operation AS (
 INSERT INTO operations(id,actor_id,operation_type,target_type,target_id,idempotency_key,fingerprint,expected_revision,result_revision,before_state,after_state,response,request_id)
 VALUES($1::uuid,$2::uuid,'release_auto_correction','release',$3::uuid,$4::uuid,'f',1,2,'{}','{}','{}','test') RETURNING id
 )
 INSERT INTO release_unscoped_model_values(release_id,field,source,mode,value,operation_id)
 SELECT $3::uuid,'album_artist','fixture','set',to_jsonb($5::text),id FROM operation`, uuid.New(), f.actorID, r.releaseID, uuid.New(), artistDisplayAlias)
		}
		refreshArtistDisplayFixtureFields(t, f.placementFixture, r.releaseID)
	}
	target := publishMergedArtistDisplayFixture(t, f.placementFixture, artistDisplayAlias, secondAlias)
	list, err := f.store.ListReleases(ctx, ListParams{Page: 1, PageSize: 10})
	if err != nil {
		t.Fatal(err)
	}
	listed := make(map[string]ReleaseSummary, len(list.Items))
	for _, release := range list.Items {
		listed[release.ID] = release
	}
	batch, err := f.store.LoadTrackSummaries(ctx, tracks)
	if err != nil {
		t.Fatal(err)
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			releaseID := releases[tc.name]
			detail, err := f.store.LoadReleaseSummary(ctx, releaseID)
			if err != nil {
				t.Fatal(err)
			}
			for _, read := range []struct {
				name    string
				summary ReleaseSummary
			}{
				{"list", listed[releaseID]},
				{"detail", detail},
				{"batch", batch[tracks[i]].Release},
			} {
				t.Run(read.name, func(t *testing.T) {
					if read.summary.Artist != artistDisplayPrimary {
						t.Errorf("发行艺人文字 = %q，预期 %q", read.summary.Artist, artistDisplayPrimary)
					}
					if read.summary.AlbumArtist == nil || *read.summary.AlbumArtist != artistDisplayPrimary {
						t.Errorf("专辑艺人文字应为 %q，发行摘要 %+v", artistDisplayPrimary, read.summary)
					}
					assertArtistRefs(t, read.summary.ArtistRefs, "release_artist", artistDisplayPrimary, artistDisplayPrimary, target)
					assertArtistRefs(t, read.summary.AlbumArtistRefs, "album_artist", artistDisplayPrimary, artistDisplayPrimary, target)
				})
			}
			credits, err := f.store.LoadReleaseCredits(ctx, releaseID)
			if err != nil {
				t.Fatal(err)
			}
			if len(credits) != 1 || credits[0].Role != "album_artist" {
				t.Fatalf("发行详情的专辑艺人署名 = %+v", credits)
			}
			if credits[0].Name != artistDisplayPrimary {
				t.Errorf("发行角色署名应为 %q，实际 %q", artistDisplayPrimary, credits[0].Name)
			}
			assertArtistRefs(t, credits[0].ArtistRefs, "album_artist", artistDisplayPrimary, artistDisplayPrimary, target)
		})
	}
}

func TestPostgreSQLArtistRefsTrackDisplayBySource(t *testing.T) {
	ctx := context.Background()
	f := newPlacementFixture(t)
	r := f.release("曲目艺人来源")
	scanID := uuid.New()
	f.exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1::uuid,'succeeded',NOW())`, scanID)
	cases := []struct {
		source, id, want string
		inferred         bool
	}{
		{"filename_fallback", f.track(r, "文件名曲目", "present", 100), artistDisplayPrimary, true},
		{"flac_vorbis_comment", f.track(r, "标签曲目", "present", 100), artistDisplayPrimary, false},
	}
	ids := make([]string, 0, len(cases))
	for _, tc := range cases {
		ids = append(ids, tc.id)
		f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1::uuid`, tc.id, artistDisplayAlias)
		f.exec(`INSERT INTO track_observations(track_id,scan_run_id,field_name,value,source_kind,inferred)
 VALUES($1::uuid,$2::uuid,'artist',$3,$4,$5)`, tc.id, scanID, artistDisplayAlias, tc.source, tc.inferred)
	}
	refreshArtistDisplayFixtureFields(t, f, r.releaseID)
	target := publishMergedArtistDisplayFixture(t, f, artistDisplayAlias)
	batch, err := f.store.LoadTrackSummaries(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	media, err := f.store.LoadReleaseMedia(ctx, r.releaseID)
	if err != nil {
		t.Fatal(err)
	}
	if len(media) != 1 || len(media[0].Tracks) != len(cases) {
		t.Fatalf("发行详情缺少曲目: %+v", media)
	}
	for i, tc := range cases {
		t.Run(tc.source, func(t *testing.T) {
			summary, detail := batch[tc.id], media[0].Tracks[i]
			if summary.TrackID != tc.id || detail.ID != tc.id {
				t.Fatalf("摘要或详情曲目 ID 不符: %q / %q，预期 %q", summary.TrackID, detail.ID, tc.id)
			}
			if summary.Artist != tc.want || detail.Artist != tc.want {
				t.Errorf("曲目艺人文字 = %q（摘要）/ %q（详情），预期 %q", summary.Artist, detail.Artist, tc.want)
			}
			t.Run("batch", func(t *testing.T) {
				assertArtistRefs(t, summary.ArtistRefs, "track_artist", tc.want, artistDisplayPrimary, target)
			})
			t.Run("detail", func(t *testing.T) {
				assertArtistRefs(t, detail.ArtistRefs, "track_artist", tc.want, artistDisplayPrimary, target)
			})
		})
	}
}
