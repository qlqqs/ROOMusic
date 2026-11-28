package catalog

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

func TestPostgreSQLSplitRoleCreditRefs(t *testing.T) {
	f := newPlacementFixture(t)
	release := f.release("合成署名专辑")
	programTrack := f.track(release, "程序拆分", "present", 100)
	multipleTrack := f.track(release, "同轨多条作曲署名", "present", 100)
	sameArtistTrack := f.track(release, "同一艺人的不同写法", "present", 100)
	const mainArtist = "合成主艺人"
	f.exec(`UPDATE tracks SET artist=$2 WHERE id=$1`, programTrack, mainArtist)

	seedComposer := func(track, name string, occurrence int) {
		f.exec(`INSERT INTO track_credits(track_id,role,name,position) VALUES($1,'composer',$2,$3)`, track, name, occurrence+1)
		f.exec(`INSERT INTO artist_tag_evidence(track_id,role,tag_key,occurrence_index,raw_value,source_kind)
 VALUES($1,'composer','COMPOSER',$2,$3,'tag')`, track, occurrence, name)
	}
	const programCredit = "Lou Reed, 约翰凯尔, Sterling Morrison & Maureen Ann Tucker"
	const sameArtistCredit = "Morgan Vale, morgan vale"
	seedComposer(programTrack, programCredit, 0)
	seedComposer(multipleTrack, "A", 0)
	seedComposer(multipleTrack, "B, C", 1)
	seedComposer(sameArtistTrack, sameArtistCredit, 0)
	f.exec(`INSERT INTO release_credits(release_id,role,name,position) VALUES($1,'composer',$2,1)`, release.releaseID, programCredit)
	publishArtistReadFixture(t, f)

	findArtist := func(t *testing.T, name string) string {
		t.Helper()
		return findArtistReadFixture(t, f, textnorm.Text(name))
	}
	assertCredit := func(t *testing.T, credit ReleaseCredit, raw string, names ...string) {
		t.Helper()
		if credit.Role != "composer" || credit.Name != raw || len(credit.ArtistRefs) != len(names) {
			t.Fatalf("作曲署名 = %+v，期望保留原文 %q 和引用 %q", credit, raw, names)
		}
		for i, name := range names {
			if ref := credit.ArtistRefs[i]; ref.Name != name || ref.ArtistID != findArtist(t, name) {
				t.Errorf("署名 %q 的第 %d 个引用 = %+v，期望引用 %q 的身份", raw, i+1, ref, name)
			}
		}
	}
	programNames := []string{"Lou Reed", "约翰凯尔", "Sterling Morrison", "Maureen Ann Tucker"}
	media, err := f.store.LoadReleaseMedia(t.Context(), release.releaseID)
	if err != nil {
		t.Fatal(err)
	}
	if len(media) != 1 || len(media[0].Tracks) != 3 {
		t.Fatalf("碟轨结构不符：%+v", media)
	}

	t.Run("曲目程序拆分与主署名", func(t *testing.T) {
		track := media[0].Tracks[0]
		if track.ID != programTrack || len(track.Credits) != 1 {
			t.Fatalf("曲目或角色署名数量不符：%+v", track)
		}
		assertArtistRefs(t, track.ArtistRefs, "track_artist", mainArtist, mainArtist, findArtist(t, mainArtist))
		assertCredit(t, track.Credits[0], programCredit, programNames...)
	})
	t.Run("同轨多条作曲各自关联", func(t *testing.T) {
		track := media[0].Tracks[1]
		if track.ID != multipleTrack || len(track.Credits) != 2 {
			t.Fatalf("曲目或角色署名数量不符：%+v", track)
		}
		assertCredit(t, track.Credits[0], "A", "A")
		assertCredit(t, track.Credits[1], "B, C", "B", "C")
	})
	t.Run("发行制作人员", func(t *testing.T) {
		credits, err := f.store.LoadReleaseCredits(t.Context(), release.releaseID)
		if err != nil {
			t.Fatal(err)
		}
		if len(credits) != 1 {
			t.Fatalf("发行署名数量不符：%+v", credits)
		}
		assertCredit(t, credits[0], programCredit, programNames...)
	})

	for _, tc := range []struct {
		query, track, field, original, artistName string
	}{
		{"Sterling Morrison", programTrack, "artist_alias", "Sterling Morrison", "Sterling Morrison"},
		{programCredit, programTrack, "credit", programCredit, ""},
		{sameArtistCredit, sameArtistTrack, "credit", sameArtistCredit, "Morgan Vale"},
	} {
		t.Run("搜索/"+tc.query, func(t *testing.T) {
			result := searchFixturePage(t, f.store, "tracks", tc.query)
			items := result.Items.([]SearchTrackItem)
			if result.CatalogState.SearchMode != "normalized" || len(items) != 1 || items[0].TrackID != tc.track {
				t.Fatalf("规范化搜索 %q 命中的曲目不符：%+v", tc.query, result)
			}
			match := items[0].Match
			if match.Field != tc.field || match.Original != tc.original || match.Role == nil || *match.Role != "composer" || match.TrackID == nil || *match.TrackID != tc.track {
				t.Fatalf("搜索 %q 的作曲署名命中不符：%+v", tc.query, match)
			}
			if tc.artistName == "" {
				if match.ArtistID != nil {
					t.Fatalf("多身份署名 %q 应返回空 artist_id，实际为 %s", tc.query, *match.ArtistID)
				}
				return
			}
			want := findArtist(t, tc.artistName)
			if match.ArtistID == nil || *match.ArtistID != want {
				t.Fatalf("搜索 %q 的艺人引用不符：%+v，期望 %s", tc.query, match, want)
			}
		})
	}
}
