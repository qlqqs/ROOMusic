package program

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 用零起点的曲表下标指定换用其他录音的位置。
func isrcAlbumFixture(count int, changed ...int) (catalog.CurationEvidence, sources.Release) {
	e, r := b3Album(count)
	r.Complete = true
	r.Group.Title, r.Group.FirstReleaseDate, r.Group.PrimaryType = r.Title, "2020", "Album"
	r.Media[0].TrackCount = count
	for i := range e.Tracks {
		code := fmt.Sprintf("USABC230%04d", i+1)
		e.Tracks[i].Identifiers["isrc"] = []string{code}
		tr := &r.Media[0].Tracks[i]
		tr.Title, tr.ISRCs = e.Tracks[i].Title, []string{code}
		if slices.Contains(changed, i) {
			length := int64(180000)
			tr.RecordingID, tr.Title = fmt.Sprintf("alternate-%d", i+1), fmt.Sprintf("另一首%d", i+1)
			tr.ISRCs, tr.LengthMS = []string{fmt.Sprintf("USABC240%04d", i+1)}, &length
		}
	}
	return e, r
}

func numberedAlbumWithISRCDisagreements() (catalog.CurationEvidence, sources.Release) {
	e, r := isrcAlbumFixture(30)
	e.Barcodes = []string{r.Barcode}
	e.BarcodeAuthenticity = []metadata.Authenticity{metadata.Real}
	e.CatalogNumber = r.Labels[0].CatalogNumber
	e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real, "label": metadata.Real}
	e.GroupChangeSource = "manual"
	for i := range e.Tracks {
		e.Tracks[i].Authenticity = map[string]metadata.Authenticity{"title": metadata.Real}
	}
	r.Media[0].Tracks[5].ISRCs = []string{"USABC2400006"}
	r.Media[0].Tracks[21].ISRCs = []string{"USABC2400022"}
	return e, r
}

func TestAlbumNumberedISRCDisagreements(t *testing.T) {
	for _, tc := range []struct {
		name, method, variant string
	}{
		{"条码命中且两首录音码差异都有佐证", "barcode", ""},
		{"目录号命中且两首录音码差异都有佐证", "catalog_number", ""},
		{"目录号命中的地区版条码不同", "catalog_number", "regional"},
		{"一首录音码不符且时长超出严格线", "barcode", "length"},
		{"一首录音码不符且曲名不同", "barcode", "title"},
		{"名字查询即使曲名时长吻合也保留录音码冲突", "search", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := numberedAlbumWithISRCDisagreements()
			differences := []string{"isrc_mismatch"}
			switch tc.variant {
			case "regional":
				r.Barcode = "4006381333931"
				differences = append(differences, "barcode_mismatch")
			case "length":
				length := int64(106000)
				r.Media[0].Tracks[21].LengthMS = &length
			case "title":
				r.Media[0].Tracks[21].Title = "另一首录音"
			}
			got := DecideAlbum(e, tc.method, []sources.Release{r})
			if tc.variant == "length" || tc.variant == "title" || tc.method == "search" {
				requireAlbumBlockedBy(t, got, "isrc_mismatch")
				if slices.Contains(got.Candidates[0].Verification.AcceptedDifferences, "isrc_mismatch") {
					t.Fatalf("有一首缺乏佐证时不能同时接受录音码差异：%+v", got.Candidates[0].Verification)
				}
				return
			}

			wantMatch(t, got, "matched")
			requireAcceptedAlbumDifferences(t, got.AcceptedDifferences, differences...)
			if got.Level != "release" || got.Release == nil || got.Release.ID != r.ID || len(got.Pairs) != len(e.Tracks) ||
				got.MultipleEditions || tc.variant != "regional" && got.reviewEdition() {
				t.Fatalf("应认到版本 %q 并配对 %d 首，实际 %+v", r.ID, len(e.Tracks), got)
			}
		})
	}
}

func isrcAlbumProbe(e catalog.CurationEvidence, editions ...sources.Release) *programSearchProbe {
	byCode := map[string]sources.Recording{}
	details := map[string]sources.Release{}
	for _, r := range editions {
		details[r.ID] = r
		for _, disc := range r.Media {
			for _, track := range disc.Tracks {
				for _, code := range track.ISRCs {
					rec := byCode[code]
					rec.ID, rec.ISRCs = track.RecordingID, []string{code}
					rec.Releases = append(rec.Releases, sources.Release{ID: r.ID, Title: r.Title})
					byCode[code] = rec
				}
			}
		}
	}
	// 只为其他版本没有收录的录音提供异名合辑，保证各录音的发行清单无交集。
	for i, track := range e.Tracks {
		code := track.Identifiers["isrc"][0]
		if _, ok := byCode[code]; ok {
			continue
		}
		compilation := sources.Release{ID: "compilation", Title: "合成精选集", Media: []sources.Medium{{Position: 1, TrackCount: 24}}}
		byCode[code] = sources.Recording{ID: fmt.Sprintf("local-recording-%d", i+1), ISRCs: []string{code}, Releases: []sources.Release{compilation}}
	}
	return &programSearchProbe{
		b3MatchFinder: b3MatchFinder{releases: details},
		recordingsFor: func(q curation.RecordingSearch) []sources.Recording {
			var rows []sources.Recording
			for _, code := range q.ISRCs {
				rows = append(rows, byCode[code])
			}
			return rows
		},
	}
}

func requireISRCGroup(t *testing.T, got MatchResult, groupID string, differences ...string) {
	t.Helper()
	wantMatch(t, got, "matched")
	if got.Level != "release_group" || got.Rule != "isrc_majority" || got.GroupID != groupID ||
		!got.MultipleEditions || !got.reviewEdition() || got.Release != nil || got.Recording != nil ||
		len(got.Pairs) != 0 || !slices.Equal(got.AcceptedDifferences, differences) {
		t.Fatalf("期望只认组 %q、版本存疑、无逐曲配对、差异 %v，实际 %+v", groupID, differences, got)
	}
}

func TestAlbumISRCMajority(t *testing.T) {
	for _, tc := range []struct {
		name             string
		count            int
		changed          []int
		wantDifferences  []string
		secondEdition    string
		suppressedTarget string
		swapDiscs        bool
	}{
		{name: "12中10", count: 12, changed: []int{10, 11}, wantDifferences: []string{"第 1 碟第 11 首录音码不同", "第 1 碟第 12 首录音码不同"}},
		{name: "12中9", count: 12, changed: []int{9, 10, 11}},
		{name: "10中8", count: 10, changed: []int{8, 9}, wantDifferences: []string{"第 1 碟第 9 首录音码不同", "第 1 碟第 10 首录音码不同"}},
		{name: "同组两版", count: 12, changed: []int{10, 11}, secondEdition: "group", wantDifferences: []string{"第 1 碟第 11 首录音码不同", "第 1 碟第 12 首录音码不同"}},
		{name: "跨组两版", count: 12, changed: []int{10, 11}, secondEdition: "other-group"},
		{name: "发行不再提出", count: 12, changed: []int{10, 11}, suppressedTarget: "release"},
		{name: "发行组不再提出", count: 12, changed: []int{10, 11}, suppressedTarget: "release_group_match"},
		{name: "同曲序但跨碟错位", count: 12, changed: []int{11}, swapDiscs: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := isrcAlbumFixture(tc.count, tc.changed...)
			e.GroupChangeSource = "manual"
			if tc.swapDiscs {
				first, second := r.Media[0].Tracks[:6], r.Media[0].Tracks[6:]
				for i := range second {
					e.Tracks[i+6].Disc, e.Tracks[i+6].Position = 2, i+1
					second[i].Position = i + 1
				}
				e.Media = []int{1, 2}
				first[0], second[0] = second[0], first[0]
				r.Media = []sources.Medium{
					{Position: 1, TrackCount: 6, Tracks: first},
					{Position: 2, TrackCount: 6, Tracks: second},
				}
			}
			if tc.suppressedTarget != "" {
				id := r.ID
				if tc.suppressedTarget == "release_group_match" {
					id = r.Group.ID
				}
				e.Suppressions = []catalog.CurationSuppression{{
					TargetType: tc.suppressedTarget, TargetID: e.ID, Subject: "external_link",
					ValueHash: fmt.Sprintf("%x", sha256.Sum256([]byte("musicbrainz\x00"+id))),
				}}
			}
			editions := []sources.Release{r}
			if tc.secondEdition != "" {
				_, other := isrcAlbumFixture(tc.count, 0, 1)
				other.ID, other.Group.ID = "second", tc.secondEdition
				editions = append(editions, other)
			}
			f := isrcAlbumProbe(e, editions...)
			got, err := matchWithOptions(t.Context(), e, f, f, nil, MatchOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantDifferences == nil {
				wantMatch(t, got, "uncertain", "isrc_spread")
				if got.GroupID != "" || got.Release != nil || len(got.Pairs) != 0 {
					t.Fatalf("ISRC 分散时不应选定发行组、发行或逐曲配对，实际 %+v", got)
				}
				if tc.suppressedTarget != "" && !slices.ContainsFunc(got.Candidates, func(c Candidate) bool {
					return c.ExternalID == r.ID && slices.Contains(c.Conflicts, "suppressed")
				}) {
					t.Fatalf("应保留发行 %s 的不再提出依据，实际 %+v", r.ID, got.Candidates)
				}
				return
			}
			requireISRCGroup(t, got, r.Group.ID, tc.wantDifferences...)
			if got.Method != "isrc" {
				t.Fatalf("应从 ISRC 认组，实际方法 %q", got.Method)
			}
			write, err := planMatch(t.Context(), nil, e, got)
			if err != nil {
				t.Fatal(err)
			}
			wantLinks := []curation.LinkIntent{{ObjectType: "release_group_match", ObjectID: e.ID, ExternalID: r.Group.ID}}
			if !slices.Equal(write.links.Links, wantLinks) || len(write.tracks) != 0 {
				t.Fatalf("应只写发行组对应，实际对应 %+v、曲目写入 %+v", write.links.Links, write.tracks)
			}
		})
	}
}

func TestAlbumISRCMajorityExcludedBelowFourTracks(t *testing.T) {
	// 3 首即使全在同位置命中，也不适用多数认组规则。
	e, r := isrcAlbumFixture(3)
	m := uncertain(newMatch("album", "isrc"), "isrc_spread")
	m.Candidates = []Candidate{releaseCandidate("isrc", r)}
	got, ok := majorityISRCGroup(e, m, MatchSnapshot{})
	if ok || got.GroupID != "" {
		t.Fatalf("3 首全中不应走多数认组，实际 %+v", got)
	}
}

func TestAlbumISRCIncompleteMediaSummary(t *testing.T) {
	for _, tc := range []struct {
		name          string
		total         int
		changedLayout bool
	}{
		{name: "完整详情吻合", total: 8},
		{name: "完整详情碟形不同", total: 8, changedLayout: true},
		{name: "旧缓存没有发行总曲数"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := isrcAlbumFixture(8)
			albumOnDiscs(&e, &r, 2, 2, 2, 2)
			if tc.changedLayout {
				second, third := &r.Media[1], &r.Media[2]
				third.Tracks = slices.Insert(slices.Clone(third.Tracks), 0, second.Tracks[1])
				for i := range third.Tracks {
					third.Tracks[i].Position = i + 1
				}
				second.Tracks = second.Tracks[:1]
				second.TrackCount, third.TrackCount = 1, 3
			}
			r.TotalTracks = 8
			f := isrcAlbumProbe(e, r)
			recordingsFor := f.recordingsFor
			summary := r
			summary.Complete, summary.TotalTracks = false, tc.total
			summary.Media = []sources.Medium{{Position: 1, Format: "CD", TrackCount: 2}}
			if tc.total == 0 {
				var old sources.Release
				raw, err := json.Marshal(summary)
				if err != nil {
					t.Fatal(err)
				}
				var keys map[string]json.RawMessage
				if err := json.Unmarshal(raw, &keys); err != nil {
					t.Fatal(err)
				}
				if _, hasTotal := keys["TotalTracks"]; hasTotal {
					t.Fatalf("旧缓存夹具应省略发行总曲数，实际 %s", raw)
				}
				if err := json.Unmarshal(raw, &old); err != nil {
					t.Fatal(err)
				}
				summary = old
			}
			candidate := releaseCandidate("isrc", summary)
			if wrong, known := searchShape(localDiscCounts(e), len(e.Tracks), candidate); wrong || known {
				t.Errorf("仅列出第一碟时碟形应为未知，实际排除=%t、已知=%t", wrong, known)
			}
			f.recordingsFor = func(q curation.RecordingSearch) []sources.Recording {
				rows := recordingsFor(q)
				for i := range rows {
					rows[i].Releases = []sources.Release{summary}
				}
				return rows
			}
			got, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(f.calls, "release:"+r.ID) {
				t.Fatalf("应读取完整发行详情，实际调用 %v", f.calls)
			}
			if tc.changedLayout {
				wantMatch(t, got, "uncertain", "track_count")
				if got.Release != nil || got.GroupID != "" || len(got.Pairs) != 0 {
					t.Fatalf("详情碟形冲突时不应认上，实际 %+v", got)
				}
			} else {
				wantMatch(t, got, "matched")
				if got.Method != "isrc" || got.Level != "release" || got.Release == nil || got.Release.ID != r.ID ||
					len(got.Pairs) != len(e.Tracks) {
					t.Fatalf("应从 ISRC 详情认到具体版本和八首曲目，实际 %+v", got)
				}
			}
		})
	}
}

func TestAlbumISRCMajoritySelectedParity(t *testing.T) {
	e, r := isrcAlbumFixture(12, 10, 11)
	e.Title, e.GroupChangeSource = "复刻系列："+r.Title, "manual"
	// 同位置第 1 首虽换了 ISRC，但仍命中同一个录音编号。
	f := isrcAlbumProbe(e, r)
	r.Media = slices.Clone(r.Media)
	r.Media[0].Tracks = slices.Clone(r.Media[0].Tracks)
	r.Media[0].Tracks[0].ISRCs = []string{"USABC2400001"}
	f.releases[r.ID] = r
	background, err := matchWithOptions(t.Context(), e, f, f, nil, MatchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	requireISRCGroup(t, background, r.Group.ID, "第 1 碟第 11 首录音码不同", "第 1 碟第 12 首录音码不同")

	manual, err := prepareSelectedWithFinder(t, e, r.ID, &f.b3MatchFinder, background.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	requireSelectedGroupPlan(t, manual, e.ID, background.GroupID, background.Rule)
	requireISRCGroup(t, manual.match, background.GroupID, background.AcceptedDifferences...)
	if len(manual.write.tracks) != 0 {
		t.Fatalf("手动认组不应计划逐曲写入，实际 %+v", manual.write.tracks)
	}
}

func TestAlbumISRCUnrelatedCandidates(t *testing.T) {
	for _, tc := range []struct {
		name, wantConflict string
		count              int
	}{
		{name: "全是异名合辑", count: 2},
		{name: "一个候选规范化后同名", count: 2, wantConflict: "isrc_spread"},
		{name: "单首只命中异名六轨发行", count: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := isrcAlbumFixture(tc.count)
			e.Title = "難忘的一天：LIVE！"
			wantRecordings := map[string]map[string]bool{}
			var recordings []sources.Recording
			for i := range e.Tracks {
				track := &e.Tracks[i]
				code, id := track.Identifiers["isrc"][0], fmt.Sprintf("recording-%d", i+1)
				track.ExternalID = id
				wantRecordings[track.ID] = map[string]bool{id: true}
				_, remote := isrcAlbumFixture(6)
				remote.ID, remote.Title = fmt.Sprintf("compilation-%d", i+1), fmt.Sprintf("合成精选集 %d", i+1)
				remote.Group.Title = remote.Title
				remote.Artists = []sources.Credit{{Name: "合辑艺人"}}
				for j := range remote.Media[0].Tracks {
					remote.Media[0].Tracks[j].ISRCs = nil
				}
				remote.Media[0].Tracks[5].RecordingID, remote.Media[0].Tracks[5].ISRCs = id, []string{code}
				if i == 1 && tc.wantConflict != "" {
					remote.Title = "难忘的一天 - live"
					remote.Group.Title = remote.Title
				}
				recordings = append(recordings, sources.Recording{ID: id, ISRCs: []string{code}, Releases: []sources.Release{remote}})
			}
			f := &programSearchProbe{recordingsFor: func(curation.RecordingSearch) []sources.Recording { return recordings }}
			u := &unit{}
			got, err := matchWithOptions(t.Context(), e, f, f, nil, MatchOptions{retry: &u.matchCursor})
			if err != nil {
				t.Fatal(err)
			}
			prior := u.matchCursor.Truncated
			if prior == nil {
				t.Fatal("名字转查前应保留原 ISRC 冲突")
			}
			priorConflict := "isrc_spread"
			if tc.count == 1 {
				priorConflict = "track_count"
			}
			wantMatch(t, *prior, "uncertain", priorConflict)
			wantStatus := "unmatched"
			if tc.wantConflict == "" {
				wantMatch(t, got, "no_match")
			} else {
				wantMatch(t, got, "uncertain", tc.wantConflict)
				wantStatus = "conflict"
			}
			out, err := (&Worker{}).concludeMatch(t.Context(), u, e, got)
			if err != nil {
				t.Fatal(err)
			}
			if out.status != wantStatus {
				t.Fatalf("结案状态 %q，期望 %q，识别结果 %+v", out.status, wantStatus, out.match)
			}
			if tc.wantConflict != "" {
				return
			}
			if got.Release != nil || got.GroupID != "" || len(got.Pairs) != 0 ||
				out.match.Route != "" || len(out.trackRequests) != 0 || len(out.resultConflicts()) != 0 {
				t.Fatalf("异名未匹配不应留下待办、冲突或新对应，识别结果 %+v，曲目写入 %+v", out.match, out.trackRequests)
			}
			var saved struct {
				Snapshot MatchSnapshot `json:"match_snapshot"`
			}
			if err := json.Unmarshal(releaseResult(out), &saved); err != nil {
				t.Fatal(err)
			}
			snapshot := saved.Snapshot
			if snapshot.Method != "isrc" || !snapshot.CandidateSetComplete || !reflect.DeepEqual(snapshot.RecordingIDs, wantRecordings) ||
				len(snapshot.Pages) < 2 || snapshot.Pages[0].Kind != "isrc" || len(snapshot.Pages[0].IDs) != tc.count ||
				!slices.ContainsFunc(snapshot.Pages[1:], func(p SearchPage) bool { return p.Kind == "release" && len(p.IDs) == 0 }) {
				t.Fatalf("应保存逐曲录音编号 %v 及 ISRC、名字查询页，实际 %+v", wantRecordings, snapshot)
			}
		})
	}
}
