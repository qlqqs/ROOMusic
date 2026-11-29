package program

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/operations"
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
			e, r, snapshot := selectedAlbumRecordingDifferences(tc.local, tc.remote)
			finder := &b3MatchFinder{releases: map[string]sources.Release{r.ID: r}}
			plan, err := prepareSelectedWithFinder(t, e, r.ID, finder, snapshot)
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, tc.rule)
			want := []string{"acoustid_mismatch", "isrc_mismatch", "recording_tag_mismatch", "track_tag_mismatch"}
			if tc.local != tc.remote {
				want = append(want, "track_count")
			}
			requireAcceptedAlbumDifferences(t, plan.match.AcceptedDifferences, want...)
			if plan.match.Verification != nil || len(plan.write.tracks) != 0 {
				t.Fatalf("组级对应应清除版本核验与录音写入，实际核验 %+v，曲目写入 %+v", plan.match.Verification, plan.write.tracks)
			}
		})
	}

	t.Run("候选探测的差异不计入", func(t *testing.T) {
		e, r := selectedSubsetAlbum(5, 6)
		e.Tracks[0].Identifiers["isrc"] = []string{"USABC2300001"}
		r.Media[0].Tracks[0].ISRCs = []string{"USABC2300001"}
		r.Media[0].Tracks[5].ISRCs = []string{"USABC2300002"}
		plan, err := prepareSelectedRelease(t, e, r)
		if err != nil {
			t.Fatal(err)
		}
		requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "partial_subset")
		requireAcceptedAlbumDifferences(t, plan.match.AcceptedDifferences, "track_count")
	})

	t.Run("条码命中的具体版本仍拒绝录音反证", func(t *testing.T) {
		e, r, snapshot := selectedAlbumRecordingDifferences(5, 5)
		e.Barcodes = []string{r.Barcode}
		got := selectedIdentifierMatch(e, r, snapshot)
		wantMatch(t, got, "uncertain", "acoustid_mismatch", "recording_tag_mismatch", "track_tag_mismatch")
		if got.Method != "barcode" || got.Level != "" || got.Release != nil || len(got.Pairs) != 0 {
			t.Fatalf("条码只能确定候选版本，录音冲突应阻止具体版本匹配，实际 %+v", got)
		}
		requireAcceptedAlbumDifferences(t, got.AcceptedDifferences)
		if len(got.Candidates) != 1 || got.Candidates[0].Verification == nil {
			t.Fatalf("应保留候选核对证据：%+v", got.Candidates)
		}
		requireAcceptedAlbumDifferences(t, got.Candidates[0].Verification.AcceptedDifferences, "isrc_mismatch")
	})
}

func requireAcceptedAlbumDifferences(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))) {
		t.Fatalf("接受的差异为 %v，期望 %v（每项只记一次）", got, want)
	}
}

func requireSelectedAlbumRejection(t *testing.T, err error, code, conflict string) *operations.Failure {
	t.Helper()
	status, got, _ := operations.Problem(err)
	var failure *operations.Failure
	if status != http.StatusConflict || got != code || !errors.As(err, &failure) {
		t.Fatalf("应拒绝为 409 / %s，实际 %d / %s，错误 %v", code, status, got, err)
	}
	if conflict != "" && !slices.Contains(strings.Split(failure.Details["conflicts"], ","), conflict) {
		t.Fatalf("拒绝详情应包含 %s，实际 %v", conflict, failure.Details)
	}
	return failure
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
		requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "partial_subset")
		requireAcceptedAlbumDifferences(t, plan.match.AcceptedDifferences, "track_count")
	})

	mergedDiscAlbum := func() (catalog.CurationEvidence, sources.Release) {
		e, r := selectedFiveOfSixAlbum()
		e.GroupChangeSource = "manual"
		e.Tracks = append(e.Tracks, catalog.CurationTrack{ID: "local6", Title: r.Media[0].Tracks[5].Title, Disc: 1, Position: 6, DurationSeconds: 100})
		splitSelectedAlbumMedia(&r)
		return e, r
	}
	t.Run("合碟完整曲表经条码与逐曲佐证认到版本", func(t *testing.T) {
		e, r := mergedDiscAlbum()
		plan, err := prepareSelectedRelease(t, e, r)
		if err != nil {
			t.Fatal(err)
		}
		wantSoftAlbumMatch(t, plan.match, "release", r.ID, "isrc_mismatch")
		if len(plan.match.Pairs) != len(e.Tracks) || plan.match.reviewEdition() {
			t.Fatalf("合碟应完整配对且无需复查版本，实际 %+v", plan.match)
		}
	})

	t.Run("合碟完整曲表无条码仍可认组", func(t *testing.T) {
		e, r := mergedDiscAlbum()
		e.Barcodes = nil
		plan, err := prepareSelectedRelease(t, e, r)
		if err != nil {
			t.Fatal(err)
		}
		requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "structure")
		requireAcceptedAlbumDifferences(t, plan.match.AcceptedDifferences, "flattened_discs", "isrc_mismatch", "media_count_mismatch")
	})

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
		requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "partial_subset")
		requireAcceptedAlbumDifferences(t, plan.match.AcceptedDifferences, "track_count", "inferred_positions")

		e.Tracks[0].Title, e.Tracks[1].Title = e.Tracks[1].Title, e.Tracks[0].Title
		_, err = prepareSelectedRelease(t, e, r)
		requireSelectedAlbumRejection(t, err, "insufficient_corroboration", "position_conflict")
	})

	t.Run("群星同名同长按署名配对", func(t *testing.T) {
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
		requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "partial_subset")
		requireAcceptedAlbumDifferences(t, plan.match.AcceptedDifferences, "track_count", "inferred_positions")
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

func TestPrepareSelectedAlbumStructuralRejections(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       func(*catalog.CurationEvidence, *sources.Release)
	}{
		{"中间缺曲", "position_conflict", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks = slices.Delete(e.Tracks, 2, 3)
		}},
		{"曲名不符", "track_title_mismatch", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[2].Title = "另一首合成曲"
		}},
		{"时长超差", "duration_mismatch", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Tracks[2].DurationSeconds += 40
		}},
		{"专辑名不符", "title_mismatch", func(e *catalog.CurationEvidence, _ *sources.Release) {
			e.Title = "另一张合成专辑"
		}},
		{"合碟后交换两轨", "position_conflict", func(e *catalog.CurationEvidence, r *sources.Release) {
			splitSelectedAlbumMedia(r)
			e.Tracks[2].Title, e.Tracks[3].Title = e.Tracks[3].Title, e.Tracks[2].Title
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := selectedFiveOfSixAlbum()
			tc.change(&e, &r)
			plan, err := prepareSelectedRelease(t, e, r)
			requireSelectedAlbumRejection(t, err, "insufficient_corroboration", tc.reason)
			if !reflect.DeepEqual(plan, MatchPlan{}) {
				t.Fatalf("拒绝后应返回空计划，实际 %+v", plan)
			}
		})
	}

	t.Run("本地多曲且曲序靠推断时仍拒绝中间插曲", func(t *testing.T) {
		e, r := selectedSupersetAlbum()
		for i := range e.Tracks {
			e.Tracks[i].PositionInferred = true
		}
		for i := len(e.Tracks) - 1; i > 8; i-- {
			e.Tracks[i].Title = e.Tracks[i-1].Title
		}
		e.Tracks[8].Title = "合成插曲"
		plan, err := prepareSelectedRelease(t, e, r)
		requireSelectedAlbumRejection(t, err, "insufficient_corroboration", "track_title_mismatch")
		if !reflect.DeepEqual(plan, MatchPlan{}) {
			t.Fatalf("拒绝后应返回空计划，实际 %+v", plan)
		}
	})
}

func TestPrepareSelectedAlbumPreservesEditionGroupResult(t *testing.T) {
	for _, name := range []string{"条码核对确认组级", "同组多版均通过"} {
		t.Run(name, func(t *testing.T) {
			e, r := selectedSubsetAlbum(5, 5)
			e.GroupChangeSource, e.Title = "manual", "本地译名"
			r.Title, r.Group.Title = "Collected Songs", "Collected Songs"
			r.Group.FirstReleaseDate, r.Group.PrimaryType, r.Group.SecondaryTypes = "2021-02-03", "Album", []string{"Compilation"}
			releases := map[string]sources.Release{}
			multiple := name == "同组多版均通过"
			if multiple {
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
			plan, err := prepareSelectedWithFinder(t, e, r.ID, &b3MatchFinder{releases: releases}, MatchSnapshot{})
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "structure")
			got := plan.match
			if got.MultipleEditions != multiple || got.Verification != nil || got.GroupTitle != r.Group.Title ||
				got.GroupFirstReleaseDate != r.Group.FirstReleaseDate || got.GroupPrimaryType != r.Group.PrimaryType ||
				!slices.Equal(got.GroupSecondaryTypes, r.Group.SecondaryTypes) || !reflect.DeepEqual(got.Credits, r.Artists) {
				t.Fatalf("应保留版本核对确认的组级结论、首发日期、类型和公共署名，实际 %+v", got)
			}
			if multiple {
				if got.RepresentativeID != "other-edition" {
					t.Fatalf("应保留同组更早的代表版本，实际 %q", got.RepresentativeID)
				}
				requireAcceptedAlbumDifferences(t, got.AcceptedDifferences)
			} else {
				requireAcceptedAlbumDifferences(t, got.AcceptedDifferences, "catalog_mismatch", "duration_missing")
			}
		})
	}
}

func TestPrepareSelectedAlbumRecordingProof(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		isrc, fingerprint, tag bool
		differentISRC, reject  bool
	}{
		{name: "相同 ISRC", isrc: true},
		{name: "声纹命中", fingerprint: true},
		{name: "文件录音编号命中", tag: true},
		{name: "无三种标识", reject: true},
		{name: "ISRC 不同仍可由声纹佐证", fingerprint: true, differentISRC: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := paragonPartialAlbum()
			e.Tracks = e.Tracks[1:2]
			track, other := &e.Tracks[0], &r.Media[0].Tracks[1]
			track.DurationSeconds += 40
			if tc.isrc || tc.differentISRC {
				track.Identifiers["isrc"], other.ISRCs = []string{"USABC2300001"}, []string{"USABC2300001"}
				if tc.differentISRC {
					other.ISRCs[0] = "USABC2300002"
				}
			}
			if tc.tag {
				track.Identifiers["mb_recording"] = []string{other.RecordingID}
			}
			snapshot := MatchSnapshot{}
			if tc.fingerprint {
				snapshot = MatchSnapshot{Method: "acoustid", RecordingIDs: map[string]map[string]bool{track.ID: {other.RecordingID: true}}}
			}
			finder := &b3MatchFinder{releases: map[string]sources.Release{r.ID: r}}
			plan, err := prepareSelectedWithFinder(t, e, r.ID, finder, snapshot)
			if tc.reject {
				requireSelectedAlbumRejection(t, err, "insufficient_corroboration", "track_title_mismatch")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "partial_subset")
			want := []string{"track_count"}
			if tc.differentISRC {
				want = append(want, "isrc_mismatch")
			}
			requireAcceptedAlbumDifferences(t, plan.match.AcceptedDifferences, want...)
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
