package program

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func selectedFiveOfSixAlbum() (catalog.CurationEvidence, sources.Release) {
	e, r := selectedSubsetAlbum(5, 6)
	e.Title = "White Light/White Heat (45th Anniversary Edition)"
	e.Artist = "The Velvet Underground"
	r.Title, r.Group.Title, r.Artists[0].Name = e.Title, e.Title, e.Artist
	r.ID, r.Barcode = "afb5a55c-84cf-4dd7-bfef-8536cffd751f", "00602537589678"
	e.Barcodes = []string{r.Barcode}
	e.Tracks[0].Identifiers["isrc"] = []string{"USPR36805191"}
	r.Media[0].Tracks[0].ISRCs = []string{"USF096700330"}
	return e, r
}

func selectedAlbumRecordingDifferences(local, remote int) (catalog.CurationEvidence, sources.Release, MatchSnapshot) {
	e, r := selectedSubsetAlbum(max(local, remote), max(local, remote))
	e.Tracks, r.Media[0].Tracks, r.Media[0].TrackCount = e.Tracks[:local], r.Media[0].Tracks[:remote], remote
	e.GroupChangeSource = "manual"
	snapshot := MatchSnapshot{Method: "acoustid", RecordingIDs: map[string]map[string]bool{}}
	for i := range 2 {
		track, other := &e.Tracks[i], &r.Media[0].Tracks[i]
		track.Identifiers["isrc"], other.ISRCs = []string{"USABC2300001"}, []string{"USABC2300002"}
		track.Identifiers["mb_recording"] = []string{"other-recording"}
		track.Identifiers["mb_track"] = []string{"other-track"}
		snapshot.RecordingIDs[track.ID] = map[string]bool{"other-recording": true}
	}
	if local > remote {
		e.Tracks[remote].ExternalID = "local-bonus-recording"
	}
	return e, r, snapshot
}

func TestPrepareSelectedAlbumRecordingDifferences(t *testing.T) {
	for _, tc := range []struct {
		rule          string
		local, remote int
	}{
		{"partial_subset", 5, 6},
		{"partial_superset", 6, 5},
		{"structure", 5, 5},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			e, r, _ := selectedAlbumRecordingDifferences(tc.local, tc.remote)
			plan, err := prepareSelectedRelease(t, e, r)
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(e.Tracks[:min(tc.local, tc.remote)], r.Media[0].Tracks))
		})
	}
}

func requireAcceptedAlbumDifferences(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Fatalf("接受的差异为 %v，期望 %v（每项只记一次）", got, want)
	}
}

func TestPrepareSelectedAlbumTrackLayout(t *testing.T) {
	t.Run("跨碟连续子集", func(t *testing.T) {
		e, r := selectedSubsetAlbum(6, 6)
		splitSelectedAlbumMedia(&r)
		e.Media = []int{1, 2}
		e.Tracks = e.Tracks[2:5]
		for i := 1; i < len(e.Tracks); i++ {
			e.Tracks[i].Disc, e.Tracks[i].Position = 2, i
		}
		plan, err := prepareSelectedRelease(t, e, r)
		if err != nil {
			t.Fatal(err)
		}
		want := testTrackPairs(e.Tracks[:1], r.Media[0].Tracks[2:])
		want = append(want, testTrackPairs(e.Tracks[1:], r.Media[1].Tracks)...)
		requireSelectedReleasePlan(t, plan, e.ID, r, want)
	})

	mergedDiscAlbum := func() (catalog.CurationEvidence, sources.Release) {
		e, r := selectedFiveOfSixAlbum()
		e.GroupChangeSource = "manual"
		e.Tracks = append(e.Tracks, catalog.CurationTrack{ID: "local6", Title: r.Media[0].Tracks[5].Title, Disc: 1, Position: 6, DurationSeconds: 100})
		splitSelectedAlbumMedia(&r)
		return e, r
	}
	for _, name := range []string{"合碟完整曲表有条码", "合碟完整曲表无条码"} {
		t.Run(name, func(t *testing.T) {
			e, r := mergedDiscAlbum()
			if name == "合碟完整曲表无条码" {
				e.Barcodes = nil
			}
			plan, err := prepareSelectedRelease(t, e, r)
			if err != nil {
				t.Fatal(err)
			}
			want := testTrackPairs(e.Tracks[:3], r.Media[0].Tracks)
			want = append(want, testTrackPairs(e.Tracks[3:], r.Media[1].Tracks)...)
			requireSelectedReleasePlan(t, plan, e.ID, r, want)
		})
	}

	t.Run("推断曲序", func(t *testing.T) {
		e, r := selectedSubsetAlbum(6, 6)
		e.Tracks = e.Tracks[2:5]
		for i := range e.Tracks {
			e.Tracks[i].Position, e.Tracks[i].PositionInferred = i+1, true
		}
		plan, err := prepareSelectedRelease(t, e, r)
		if err != nil {
			t.Fatal(err)
		}
		requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(e.Tracks, r.Media[0].Tracks[2:]))

		e.Tracks[0].Title, e.Tracks[1].Title = e.Tracks[1].Title, e.Tracks[0].Title
		plan, err = prepareSelectedRelease(t, e, r)
		if err != nil {
			t.Fatal(err)
		}
		want := testTrackPairs([]catalog.CurationTrack{e.Tracks[0], e.Tracks[2]}, r.Media[0].Tracks[3:])
		requireSelectedReleasePlan(t, plan, e.ID, r, want)
	})

	t.Run("群星同名同长按曲名顺序配对", func(t *testing.T) {
		e, r := compilationSubsetSoundtrack(2)
		for i := range e.Tracks {
			e.Tracks[i].PositionInferred = true
		}
		tracks := r.Media[0].Tracks
		e.Tracks[1].Title, e.Tracks[1].DurationSeconds = e.Tracks[0].Title, e.Tracks[0].DurationSeconds
		tracks[1].Title, tracks[1].LengthMS = tracks[0].Title, tracks[0].LengthMS
		tracks[0].Artists, tracks[1].Artists = tracks[1].Artists, tracks[0].Artists
		plan, err := prepareSelectedRelease(t, e, r)
		if err != nil {
			t.Fatal(err)
		}
		requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(e.Tracks, tracks))
	})
}

func splitSelectedAlbumMedia(r *sources.Release) {
	first := r.Media[0]
	second := sources.Medium{Position: 2, Format: first.Format, TrackCount: len(first.Tracks) - 3, Tracks: first.Tracks[3:]}
	for i := range second.Tracks {
		second.Tracks[i].Position = i + 1
	}
	first.Tracks, first.TrackCount = first.Tracks[:3], 3
	r.Media = []sources.Medium{first, second}
}

func TestPrepareSelectedAlbumStructuralDifferences(t *testing.T) {
	for _, name := range []string{"中间缺曲", "曲名不符", "时长超差", "专辑名不符", "合碟后交换两轨"} {
		t.Run(name, func(t *testing.T) {
			e, r := selectedFiveOfSixAlbum()
			local, remote := e.Tracks, r.Media[0].Tracks[:5]
			switch name {
			case "中间缺曲":
				e.Tracks = slices.Delete(e.Tracks, 2, 3)
				local, remote = e.Tracks, slices.Delete(slices.Clone(remote), 2, 3)
			case "曲名不符":
				e.Tracks[2].Title = "另一首合成曲"
				local, remote = slices.Delete(slices.Clone(local), 2, 3), slices.Delete(slices.Clone(remote), 2, 3)
			case "时长超差":
				e.Tracks[2].DurationSeconds += 40
			case "专辑名不符":
				e.Title = "另一张合成专辑"
			case "合碟后交换两轨":
				splitSelectedAlbumMedia(&r)
				e.Tracks[2].Title, e.Tracks[3].Title = e.Tracks[3].Title, e.Tracks[2].Title
				local, remote = slices.Delete(slices.Clone(local), 3, 4), slices.Delete(slices.Clone(remote), 2, 3)
			}
			plan, err := prepareSelectedRelease(t, e, r)
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(local, remote))
		})
	}
}

func TestPrepareSelectedAlbumKeepsChosenEdition(t *testing.T) {
	for _, name := range []string{"条码核对所需的时长缺失", "同组有另一个版本"} {
		t.Run(name, func(t *testing.T) {
			e, r := selectedSubsetAlbum(5, 5)
			e.GroupChangeSource, e.Title = "manual", "本地译名"
			r.Title, r.Group.Title = "Collected Songs", "Collected Songs"
			r.Group.FirstReleaseDate, r.Group.PrimaryType, r.Group.SecondaryTypes = "2021-02-03", "Album", []string{"Compilation"}
			releases := map[string]sources.Release{}
			if name == "同组有另一个版本" {
				r.Date = "2022"
				other := r
				other.ID, other.Date = "other-edition", "2021"
				releases[other.ID] = other
			} else {
				e.Barcodes, e.BarcodeAuthenticity = []string{r.Barcode}, []metadata.Authenticity{metadata.Real}
				e.CatalogNumber = "CAT-2"
				for i := range e.Tracks {
					e.Tracks[i].DurationSeconds = 0
				}
				if got := decideAlbum(e, "search", []sources.Release{r}, MatchSnapshot{}); got.Status == "matched" {
					t.Fatalf("合成样本应需要条码才能确认，实际 %+v", got)
				}
			}
			releases[r.ID] = r
			finder := &b3MatchFinder{releases: releases}
			plan, err := prepareSelectedWithFinder(t, e, r.ID, finder)
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(e.Tracks, r.Media[0].Tracks))
			group := plan.match.Release.Group
			if !slices.Equal(finder.releaseReads, []string{r.ID}) || group.Title != r.Group.Title ||
				group.FirstReleaseDate != r.Group.FirstReleaseDate || group.PrimaryType != r.Group.PrimaryType ||
				!slices.Equal(group.SecondaryTypes, r.Group.SecondaryTypes) {
				t.Fatalf("应读取所选发行和它所属的发行组详情，实际读取 %v，发行组 %+v", finder.releaseReads, group)
			}
		})
	}
}

func TestProgramSelectedAlbumSamplesRetainStrictRules(t *testing.T) {
	t.Run("五比六首", func(t *testing.T) {
		e, r := selectedFiveOfSixAlbum()
		got := DecideAlbum(e, "search", []sources.Release{r})
		wantMatch(t, got, "uncertain", "track_count")
		if rule, count := partialAlbumRule(e, r, MatchSnapshot{}); rule != "" || count != 0 {
			t.Fatalf("后台须拒绝 ISRC 不同的部分曲表，实际 %q / %d", rule, count)
		}
		e.Tracks[0].Identifiers["isrc"] = slices.Clone(r.Media[0].Tracks[0].ISRCs)
		got = DecideAlbum(e, "search", []sources.Release{r})
		wantSoftAlbumMatch(t, got, "release_group", r.Group.ID)
		if got.Rule != "partial_subset" {
			t.Fatalf("ISRC 恢复一致后应通过部分曲表规则，实际 %q", got.Rule)
		}
	})

	for _, tc := range []struct {
		name          string
		local, remote int
	}{
		{"子集", 5, 6},
		{"超集", 6, 5},
		{"完整曲表", 5, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r, snapshot := selectedAlbumRecordingDifferences(tc.local, tc.remote)
			got := checkAlbumCandidates(e, "search", []sources.Release{r}, snapshot)
			want := []string{"track_count"}
			if tc.local == tc.remote {
				want = []string{"acoustid_mismatch", "isrc_mismatch", "recording_tag_mismatch", "track_tag_mismatch"}
			}
			wantMatch(t, got, "uncertain", want...)
			if got.Level != "" || got.GroupID != "" || got.Release != nil || len(got.AcceptedDifferences) != 0 {
				t.Fatalf("后台应保留冲突，实际 %+v", got)
			}
		})
	}

	t.Run("散曲仍拒绝录音反证", func(t *testing.T) {
		e, r, _ := selectedAlbumRecordingDifferences(5, 5)
		e.CandidateKind, e.Tracks = "loose_unknown", e.Tracks[:1]
		e.Tracks[0].Artist = e.Artist
		other := r.Media[0].Tracks[0]
		rec := sources.Recording{ID: other.RecordingID, Title: other.Title, Artists: r.Artists, LengthMS: other.LengthMS, ISRCs: other.ISRCs}
		got := DecideSingle(e, "search", []sources.Recording{rec})
		wantMatch(t, got, "uncertain", "isrc_mismatch", "recording_tag_mismatch")
		if got.Recording != nil || len(got.Pairs) != 0 || len(got.AcceptedDifferences) != 0 {
			t.Fatalf("散曲识别应保留录音反证，实际 %+v", got)
		}
	})
}
