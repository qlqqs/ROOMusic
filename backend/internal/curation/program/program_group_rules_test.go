package program

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestProgramAlbumGroupSummary(t *testing.T) {
	for _, tc := range []struct {
		name, status, level, rule string
		versions, tracks, reads   int
	}{
		{"one", "matched", "release", "structure", 1, 5, 1},
		{"two", "matched", "release_group", "unique_group", 2, 5, 0},
		{"barcode_mismatch", "matched", "release_group", "structure", 2, 5, 2},
		{"catalog_mismatch", "matched", "release_group", "structure", 2, 5, 2},
		{"media_format_mismatch", "matched", "release", "structure", 2, 5, 2},
		{"three", "matched", "release_group", "unique_group", 3, 5, 0},
		{"four", "matched", "release_group", "unique_group", 4, 5, 0},
		{"many", "matched", "release_group", "unique_group", 7, 5, 0},
		{"inferred-title", "matched", "release_group", "unique_group", 4, 5, 1},
		{"different-groups", "uncertain", "", "", 4, 5, 0},
		{"compilation", "matched", "release_group", "structure", 4, 5, 4},
		{"classical", "matched", "release_group", "structure", 4, 5, 4},
		{"four-tracks", "matched", "release_group", "structure", 4, 4, 4},
		{"truncated", "uncertain", "", "", 4, 5, 0},
		{"all-blocked", "no_usable_candidates", "", "", 4, 5, 0},
		{"partly-blocked", "matched", "release_group", "unique_group", 4, 5, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, base := b3Album(tc.tracks)
			e.Compilation, e.Classical = tc.name == "compilation", tc.name == "classical"
			if e.Compilation {
				base.Artists[0].ArtistID = variousArtistsID
			}
			e.Tracks[0].TitleInferred = tc.name == "inferred-title"
			base.Media[0].Tracks[0].Title = "外部首曲"
			base.Group.FirstReleaseDate = "1998-04-03"
			f := &b3MatchFinder{releases: map[string]sources.Release{}}
			count, offset := tc.versions, 0
			page := curation.ReleasePage{PageInfo: curation.PageInfo{Count: &count, Offset: &offset, Limit: 100, Returned: tc.versions, Complete: tc.name != "truncated"}}
			if tc.name == "truncated" {
				count = 101
			}
			for i := range tc.versions {
				r := base
				r.ID, r.Date, r.Complete = fmt.Sprintf("remote-%d", i), fmt.Sprint(2020-i), true
				if tc.name == "different-groups" && i == 0 {
					r.Group.ID = "other-group"
				}
				r.Media = slices.Clone(r.Media)
				if tc.name == "media_format_mismatch" {
					e.MediaType = "CD"
					r.Media[0].Format = []string{"CD-R", "Vinyl"}[i]
				}
				if i == 1 {
					switch tc.name {
					case "barcode_mismatch":
						e.Barcodes = []string{base.Barcode}
						r.Barcode = "4006381333931"
					case "catalog_mismatch":
						e.CatalogNumber = base.Labels[0].CatalogNumber
						r.Labels = []sources.Label{{Name: base.Labels[0].Name, CatalogNumber: "CAT-2"}}
					}
				}
				f.releases[r.ID] = r
				r.Complete, r.Media = false, []sources.Medium{{Position: 1, Format: r.Media[0].Format, TrackCount: tc.tracks}}
				page.Items = append(page.Items, r)
				if tc.name == "all-blocked" || tc.name == "partly-blocked" && i == 0 {
					e.Suppressions = append(e.Suppressions, catalog.CurationSuppression{TargetType: "release", TargetID: e.ID,
						Subject: "external_link", ValueHash: fmt.Sprintf("%x", sha256.Sum256([]byte("musicbrainz\x00"+r.ID)))})
				}
			}
			got, err := decideSearchAlbum(t.Context(), e, albumPageResult(page, false), &searchDetails{finder: f, attempted: map[string]bool{}})
			if err != nil || got.Status != tc.status || got.Level != tc.level || got.Rule != tc.rule || len(f.releaseReads) != tc.reads {
				t.Fatalf("结论 %s/%s/%s，详情 %v，冲突 %v，错误 %v，期望 %s/%s/%s，详情 %d 次",
					got.Status, got.Level, got.Rule, f.releaseReads, got.Conflicts, err, tc.status, tc.level, tc.rule, tc.reads)
			}
			if tc.level == "release_group" && (got.GroupID != base.Group.ID || got.GroupFirstReleaseDate != "1998-04-03" ||
				got.Release != nil || len(got.Pairs) != 0 || got.Route != "") {
				t.Fatalf("组级结果含版级对应、录音或待定路线，或缺少组首发：%+v", got)
			}
			switch tc.name {
			case "barcode_mismatch", "catalog_mismatch":
				wantSoftAlbumMatch(t, got, "release_group", base.Group.ID, tc.name)
				if got.RepresentativeID != "" || len(got.TrackTitles) != 0 {
					t.Fatalf("存在版本差异时不应补代表版曲名：%+v", got)
				}
			case "media_format_mismatch":
				if got.Release == nil || got.Release.ID != "remote-0" || !slices.ContainsFunc(got.Candidates, func(c Candidate) bool {
					return c.ExternalID == "remote-1" && c.Verification != nil && slices.Contains(c.Verification.AcceptedDifferences, tc.name)
				}) {
					t.Fatalf("应认到 CD-R 版并保留黑胶候选的介质差异：%+v", got)
				}
			}
			if tc.name == "inferred-title" && (!slices.Equal(f.releaseReads, []string{"remote-3"}) ||
				got.RepresentativeID != "remote-3" || got.TrackTitles[e.Tracks[0].ID] != "外部首曲") {
				t.Fatalf("推断曲名应只读最早版本：%v，代表版 %q，曲名 %v", f.releaseReads, got.RepresentativeID, got.TrackTitles)
			}
		})
	}
}

func TestProgramAlbumGroupAlignment(t *testing.T) {
	for _, tc := range []struct {
		name    string
		aligned int
	}{
		{"同组 61/62", 61},
		{"分属两组", 61},
		{"低于八成 49/62", 49},
		{"古典", 61},
		{"合辑", 61},
		{"四首", 4},
		{"曲序相同时长冲突", 6},
		{"发行组不再提出", 61},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var e catalog.CurationEvidence
			var base sources.Release
			if tc.name == "曲序相同时长冲突" {
				e, base = b3Album(6)
				albumOnDiscs(&e, &base, 6)
				e.Tracks[0].DurationSeconds += 30
				e.Tracks[1].DurationSeconds += 30
			} else if tc.name == "四首" {
				e, base = b3Album(9)
				albumOnDiscs(&e, &base, 9)
				e.Tracks = e.Tracks[:4]
				// 旧的部分核对会比较时长，对齐规则只比较曲名。
				e.Tracks[0].DurationSeconds = 300
			} else {
				e, base = b3Album(62)
				albumOnDiscs(&e, &base, 31, 31)
				// 第一碟插入隐藏曲，第二碟末曲缺失。
				hidden := sources.Track{ID: "hidden", Title: "隐藏曲", RecordingID: "hidden-rec", LengthMS: base.Media[0].Tracks[0].LengthMS}
				base.Media[0].Tracks = slices.Insert(slices.Clip(base.Media[0].Tracks), 10, hidden)
				base.Media[1].Tracks = base.Media[1].Tracks[:30]
				for i := range 61 - tc.aligned {
					base.Media[1].Tracks[i].Title = fmt.Sprintf("不同曲目 %d", i+1)
				}
			}
			e.Classical, e.Compilation = tc.name == "古典", tc.name == "合辑"
			if e.Compilation {
				e.Artist = "Various Artists"
				base.Artists = []sources.Credit{{Name: e.Artist, ArtistID: variousArtistsID}}
			}
			base.Group.Title, base.Group.PrimaryType, base.Group.FirstReleaseDate = base.Title, "Album", "2020"
			base.TotalTracks, base.Complete = 0, true
			for i := range base.Media {
				disc := &base.Media[i]
				disc.TrackCount = len(disc.Tracks)
				base.TotalTracks += disc.TrackCount
				for j := range disc.Tracks {
					disc.Tracks[j].Position = j + 1
				}
			}
			if tc.name == "发行组不再提出" {
				e.Suppressions = []catalog.CurationSuppression{{TargetType: "release_group_match", TargetID: e.ID,
					Subject: "external_link", ValueHash: fmt.Sprintf("%x", sha256.Sum256([]byte("musicbrainz\x00"+base.Group.ID)))}}
			}
			if got := alignedTrackCount(e, base); got != tc.aligned {
				t.Fatalf("对齐 %d 首，期望 %d 首", got, tc.aligned)
			}
			f := &b3MatchFinder{releases: map[string]sources.Release{}}
			var summaries []sources.Release
			editions := 2
			if tc.name == "曲序相同时长冲突" {
				editions = 1
			}
			for i := range editions {
				r := base
				r.ID = fmt.Sprintf("version-%d", i)
				if tc.name == "分属两组" && i == 1 {
					r.Group.ID = "another-group"
				}
				f.releases[r.ID] = r
				r.Complete, r.Media = false, slices.Clone(r.Media)
				for j := range r.Media {
					r.Media[j].Tracks = nil
				}
				summaries = append(summaries, r)
			}
			online, err := decideSearchAlbum(t.Context(), e, albumPageResult(editionPage(summaries...), false),
				&searchDetails{finder: f, attempted: map[string]bool{}})
			if err != nil {
				t.Fatal(err)
			}
			offline := replayMatch(e, online.Candidates, online.Conflicts, online.Snapshot)
			for _, got := range []MatchResult{online, offline} {
				if tc.name != "同组 61/62" {
					if got.Status == "matched" || got.GroupID != "" || got.Release != nil || len(got.Pairs) != 0 {
						t.Errorf("应拒绝认组，实际 %s/%s/%s，组 %q，冲突 %v", got.Status, got.Level, got.Rule, got.GroupID, got.Conflicts)
					}
					continue
				}
				wantMatch(t, got, "matched")
				if got.Level != "release_group" || got.Rule != "group_alignment" || got.GroupID != base.Group.ID ||
					!got.MultipleEditions || !got.reviewEdition() || !slices.Equal(got.AcceptedDifferences, []string{"track_count"}) ||
					got.Release != nil || len(got.Pairs) != 0 || len(got.TrackTitles) != 0 ||
					got.RepresentativeID != "" || got.Verification != nil || got.Route != "" {
					t.Errorf("应只认组、接受曲数差异且标记版本存疑，实际 %s/%s/%s，组 %q，差异 %v，路线 %q",
						got.Status, got.Level, got.Rule, got.GroupID, got.AcceptedDifferences, got.Route)
				}
			}
		})
	}
}

func TestProgramPartialAlbumNamesOnlineAndReplay(t *testing.T) {
	for _, shape := range []struct {
		name, rule    string
		local, remote int
	}{
		{"missing-track", "partial_subset", 4, 5},
		{"bonus-tail", "partial_superset", 5, 4},
		{"short-ep", "partial_superset", 4, 2},
	} {
		for _, names := range []string{"same-key", "different-title", "different-artist"} {
			t.Run(shape.name+"/"+names, func(t *testing.T) {
				e, r := b3Album(max(shape.local, shape.remote))
				e.Tracks, r.Media[0].Tracks = e.Tracks[:shape.local], r.Media[0].Tracks[:shape.remote]
				r.Complete = true
				for i := range r.Media[0].Tracks {
					r.Media[0].Tracks[i].Title = fmt.Sprintf("曲%d", i+1)
				}
				switch names {
				case "same-key":
					e.Title, r.Title = "Signal–Archive", "Signal Archive"
				case "different-title":
					r.Title = "另一张专辑"
				case "different-artist":
					r.Artists[0].Name = "另一支乐队"
				}
				f := &programSearchProbe{releasesFor: func(curation.ReleaseSearch) []sources.Release { return []sources.Release{r} }}
				online, err := Match(t.Context(), e, f, f)
				if err != nil {
					t.Fatal(err)
				}
				offline := replayMatch(e, online.Candidates, online.Conflicts, online.Snapshot)
				if names == "same-key" {
					for _, got := range []MatchResult{online, offline} {
						if got.Status != "matched" || got.Level != "release_group" || got.GroupID != r.Group.ID ||
							got.Rule != shape.rule || got.Release != nil || len(got.Pairs) > 0 {
							t.Fatalf("同键部分吻合应认到组，结果 %s/%s/%s，冲突 %v", got.Status, got.Level, got.Rule, got.Conflicts)
						}
					}
				} else {
					for _, got := range []MatchResult{online, offline} {
						if got.Status != "uncertain" || got.GroupID != "" || got.Release != nil || len(got.Pairs) > 0 {
							t.Fatalf("异名部分吻合应保留内部核对证据，结果 %s/%s/%s，冲突 %v", got.Status, got.Level, got.Rule, got.Conflicts)
						}
					}
				}
			})
		}
	}
}

func TestProgramGroupYearField(t *testing.T) {
	e, _ := b3Album(5)
	fresh := groupFields(e, MatchResult{Rule: "partial_subset", GroupFirstReleaseDate: "1998-04-03"})
	if len(fresh) != 1 || fresh["year"].Value != 1998 {
		t.Fatalf("组首发年份自动写入 = %+v", fresh)
	}
	raw, err := json.Marshal(fresh["year"])
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, date string
		change     func(*catalog.CurationEvidence)
	}{
		{"no-date", "", nil}, {"invalid-date", "19xx", nil},
		{"existing-year", "1998", func(e *catalog.CurationEvidence) { e.Year = 2017 }},
		{"manual-year", "1998", func(e *catalog.CurationEvidence) { e.Corrected = map[string]bool{"year": true} }},
		{"automatic-year", "1998", func(e *catalog.CurationEvidence) { e.Automatic = map[string]bool{"year": true} }},
		{"suppressed-year", "1998", func(e *catalog.CurationEvidence) {
			e.Suppressions = []catalog.CurationSuppression{{TargetType: "release", TargetID: e.ID, Subject: "year",
				ValueHash: fmt.Sprintf("%x", sha256.Sum256(raw))}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ev := e
			if tc.change != nil {
				tc.change(&ev)
			}
			got := groupFields(ev, MatchResult{Rule: "partial_subset", GroupFirstReleaseDate: tc.date})
			if tc.date == "1998" && tc.name != "suppressed-year" {
				if got["year"].Value != 1998 {
					t.Fatalf("外部年份=%+v", got)
				}
			} else if len(got) != 0 {
				t.Fatalf("意外的年份写入 %+v", got)
			}
		})
	}
}
