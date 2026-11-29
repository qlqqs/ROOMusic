package program

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func selectedSupersetAlbum() (catalog.CurationEvidence, sources.Release) {
	e, r := selectedSubsetAlbum(13, 13)
	e.Barcodes = []string{"987654321098"}
	r.Media[0].Tracks = r.Media[0].Tracks[:12]
	r.Media[0].TrackCount = 12
	r.Group.FirstReleaseDate, r.Group.PrimaryType = "2025", "Album"
	return e, r
}

func prepareSelectedRelease(t *testing.T, e catalog.CurationEvidence, r sources.Release) (MatchPlan, error) {
	t.Helper()
	finder := &b3MatchFinder{releases: map[string]sources.Release{r.ID: r}}
	return prepareSelectedWithFinder(t, e, r.ID, finder, MatchSnapshot{})
}

func prepareSelectedWithFinder(t *testing.T, e catalog.CurationEvidence, id string, finder *b3MatchFinder, snapshot MatchSnapshot) (MatchPlan, error) {
	t.Helper()
	db := sql.OpenDB(selectedSourceSettings{})
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	gate := curation.NewSources(db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: finder})
	matcher := NewModelMatcher(db, nil, gate)
	ctx := curation.WithManualSourceActor(t.Context(), "admin")
	return matcher.prepareSelected(ctx, e, Candidate{ExternalID: id, Entity: "release", Source: "musicbrainz", Method: "model"}, snapshot, true)
}

// 内存连接提供来源闸门设置和空的原文快照查询结果。
type selectedSourceSettings struct{}

func (selectedSourceSettings) Connect(context.Context) (driver.Conn, error) {
	return selectedSourceSettings{}, nil
}

func (selectedSourceSettings) Driver() driver.Driver { return nil }
func (selectedSourceSettings) Close() error          { return nil }
func (selectedSourceSettings) Begin() (driver.Tx, error) {
	return selectedSourceSettings{}, nil
}

func (selectedSourceSettings) Commit() error   { return nil }
func (selectedSourceSettings) Rollback() error { return nil }

func (selectedSourceSettings) Prepare(query string) (driver.Stmt, error) {
	return nil, fmt.Errorf("内存连接不支持该语句 %q", query)
}

func (selectedSourceSettings) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.HasPrefix(query, "SELECT paused,enabled,"):
		return &selectedSettingsRow{false, false, nil, nil, "", int64(0), int64(272000), int64(4)}, nil
	case strings.HasPrefix(query, "SELECT enabled FROM curation_source_settings"):
		return &selectedSettingsRow{true}, nil
	case strings.HasPrefix(query, "SELECT id,body,fetched_at FROM external_snapshots"):
		return &selectedSettingsRow{}, nil
	default:
		return nil, fmt.Errorf("内存连接不支持该查询 %q", query)
	}
}

type selectedSettingsRow []driver.Value

func (r *selectedSettingsRow) Columns() []string { return make([]string, len(*r)) }
func (*selectedSettingsRow) Close() error        { return nil }
func (r *selectedSettingsRow) Next(dest []driver.Value) error {
	if len(*r) == 0 {
		return io.EOF
	}
	copy(dest, *r)
	*r = nil
	return nil
}

func albumOnDiscs(e *catalog.CurationEvidence, r *sources.Release, counts ...int) {
	tracks := r.Media[0].Tracks
	e.Media, r.Media = nil, nil
	offset := 0
	for i, count := range counts {
		disc := i + 1
		e.Media = append(e.Media, disc)
		r.Media = append(r.Media, sources.Medium{Position: disc, Format: "CD", TrackCount: count, Tracks: tracks[:count]})
		for j := range count {
			track := &e.Tracks[offset+j]
			track.Disc, track.Position = disc, j+1
			tracks[j].Position, tracks[j].Title = j+1, track.Title
		}
		tracks = tracks[count:]
		offset += count
	}
}

func TestAlbumExtraMediaSelectedParity(t *testing.T) {
	for _, tc := range []struct {
		format, method string
		counts         []int
		insert         int
		video          bool
	}{
		{"DVD-Video", "barcode", []int{13, 18, 14, 16}, 4, true},
		{"DVD", "search", []int{3, 3}, 1, true},
		{"CD", "barcode", []int{3, 3}, 1, false},
		{"DVD-Audio", "barcode", []int{3, 3}, 1, false},
	} {
		t.Run(tc.format, func(t *testing.T) {
			total := 0
			for _, count := range tc.counts {
				total += count
			}
			e, r := pairedAlbum(total)
			e.GroupChangeSource = "manual"
			if tc.method == "search" {
				e.Barcodes, e.CatalogNumber = nil, ""
			} else {
				e.BarcodeAuthenticity = []metadata.Authenticity{metadata.Real}
			}
			r.Complete = true
			r.Group.Title, r.Group.PrimaryType, r.Group.FirstReleaseDate = r.Title, "Album", "2020"
			albumOnDiscs(&e, &r, tc.counts...)
			_, extra := pairedAlbum(2)
			disc := extra.Media[0]
			disc.Format, disc.TrackCount = tc.format, 2
			for i := range disc.Tracks {
				track := &disc.Tracks[i]
				track.Title, track.ID, track.RecordingID = "额外曲目", "extra-"+track.ID, "extra-"+track.RecordingID
			}
			r.Media = slices.Insert(r.Media, tc.insert, disc)
			r.TotalTracks = total + disc.TrackCount
			summary := r
			summary.Complete, summary.Media = false, slices.Clone(r.Media)
			counts := curation.ReleaseCounts{Total: &r.TotalTracks}
			for i := range r.Media {
				r.Media[i].Position = i + 1
				summary.Media[i] = r.Media[i]
				summary.Media[i].Tracks = nil
				counts.Media = append(counts.Media, &summary.Media[i].TrackCount)
			}
			f := &round2PageFinder{
				programSearchProbe: programSearchProbe{b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{r.ID: r}}},
				page: func(q curation.ReleaseSearch) curation.ReleasePage {
					if tc.method == "barcode" && len(q.Barcodes) == 0 || tc.method == "search" && q.Title == "" {
						return curation.ReleasePage{PageInfo: curation.PageInfo{Complete: true}}
					}
					return curation.ReleasePage{Items: []sources.Release{summary}, PageInfo: curation.PageInfo{Complete: true},
						Counts: map[string]curation.ReleaseCounts{r.ID: counts}}
				},
			}
			background, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			manual, manualErr := prepareSelectedWithFinder(t, e, r.ID, &f.b3MatchFinder, background.Snapshot)
			if !tc.video {
				if background.Level == "release" || slices.Contains(background.AcceptedDifferences, "video_media_absent") {
					t.Errorf("外部多一张音频碟时后台不得认到具体版本或记录视频碟差异，实际 %s/%s/%s，差异 %v",
						background.Status, background.Level, background.Rule, background.AcceptedDifferences)
				}
				if background.Status == "matched" && (background.Rule != "partial_subset" || background.Level != "release_group") {
					t.Errorf("外部多一张音频碟时后台应按 partial_subset 认到发行组，实际 %s/%s/%s",
						background.Status, background.Level, background.Rule)
				}
				if status, _, _ := operations.Problem(manualErr); status != http.StatusConflict {
					t.Fatalf("外部多一张音频碟时点名应拒绝，实际 %v，结论 %+v", manualErr, manual.match)
				}
				return
			}
			if background.Method != tc.method {
				t.Fatalf("应通过 %q 命中，实际方法 %q，查询 %+v", tc.method, background.Method, f.queries)
			}
			for _, got := range []struct {
				entry string
				match MatchResult
				err   error
			}{
				{entry: "后台", match: background},
				{entry: "点名", match: manual.match, err: manualErr},
			} {
				verified := slices.ContainsFunc(got.match.Candidates, func(c Candidate) bool {
					return c.ExternalID == r.ID && c.Verification != nil && slices.Contains(c.Verification.AcceptedDifferences, "video_media_absent")
				})
				if got.err != nil || got.match.Status != "matched" || got.match.Level != "release" ||
					got.match.Release == nil || got.match.Release.ID != r.ID || len(got.match.Pairs) != total ||
					got.match.reviewEdition() || got.match.MultipleEditions ||
					!slices.Equal(got.match.AcceptedDifferences, []string{"video_media_absent"}) ||
					!verified {
					t.Errorf("%s应识别到具体版本并记录视频碟差异，实际 %s/%s，配对 %d，差异 %v，候选核对含差异=%t，错误 %v",
						got.entry, got.match.Status, got.match.Level, len(got.match.Pairs), got.match.AcceptedDifferences, verified, got.err)
				}
			}
			if !slices.Equal(manual.match.Pairs, background.Pairs) {
				t.Errorf("点名和后台的录音配对不同，点名 %v，后台 %v", manual.match.Pairs, background.Pairs)
			}
		})
	}
}

func requireSelectedGroupPlan(t *testing.T, plan MatchPlan, releaseID, groupID, rule string) {
	t.Helper()
	got := plan.match
	if got.Status != "matched" || got.Level != "release_group" || got.Rule != rule || got.GroupID != groupID || got.Release != nil || len(got.Pairs) != 0 {
		t.Fatalf("应只认到发行组 %s（%s），实际 %s / %s / %s，组 %q，版本 %v，录音配对 %v",
			groupID, rule, got.Status, got.Level, got.Rule, got.GroupID, got.Release, got.Pairs)
	}
	want := []curation.LinkIntent{{ObjectType: "release_group_match", ObjectID: releaseID, ExternalID: groupID}}
	if !slices.Equal(plan.write.links.Links, want) {
		t.Fatalf("应只计划一条发行组对应，实际 %+v", plan.write.links.Links)
	}
}

func TestAlbumISRCDisagreementsSelectedParity(t *testing.T) {
	for _, method := range []string{"barcode", "catalog_number"} {
		t.Run(method, func(t *testing.T) {
			e, r := numberedAlbumWithISRCDisagreements()
			if method == "catalog_number" {
				e.Barcodes = nil
			}
			f := &programSearchProbe{
				b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{r.ID: r}},
				releasesFor: func(q curation.ReleaseSearch) []sources.Release {
					if len(q.Barcodes) > 0 || q.CatalogNumber != "" {
						return []sources.Release{r}
					}
					return nil
				},
			}
			background, err := Match(t.Context(), e, f, f)
			if err != nil {
				t.Fatal(err)
			}
			if background.Method != method {
				t.Fatalf("后台应使用 %s，实际 %s", method, background.Method)
			}
			manual, err := prepareSelectedWithFinder(t, e, r.ID, &f.b3MatchFinder, background.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			for _, got := range []MatchResult{background, manual.match} {
				wantSoftAlbumMatch(t, got, "release", r.ID, "isrc_mismatch")
				if got.reviewEdition() || got.MultipleEditions || len(got.Pairs) != len(e.Tracks) {
					t.Fatalf("应完整配对且无版本存疑，实际 %+v", got)
				}
			}
			if !slices.Equal(manual.match.Pairs, background.Pairs) {
				t.Fatalf("点名和后台的配对不同，点名 %v，后台 %v", manual.match.Pairs, background.Pairs)
			}
		})
	}

	t.Run("未证实的录音码差异仍可进入组级核对", func(t *testing.T) {
		e, r := numberedAlbumWithISRCDisagreements()
		// 只保留两首有差异的本地 ISRC，确保组级结论来自曲表核对。
		for i := range e.Tracks {
			if i != 5 && i != 21 {
				delete(e.Tracks[i].Identifiers, "isrc")
			}
		}
		track := &r.Media[0].Tracks[21]
		track.RecordingTitle, track.Title = track.Title, "发行曲表中的另一标题"
		requireAlbumBlockedBy(t, DecideAlbum(e, "barcode", []sources.Release{r}), "isrc_mismatch")

		plan, err := prepareSelectedRelease(t, e, r)
		if err != nil {
			t.Fatal(err)
		}
		requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "structure")
		requireAcceptedAlbumDifferences(t, plan.match.AcceptedDifferences, "isrc_mismatch")
	})
}

func TestAlbumProvenRecordingNamesSelectedParity(t *testing.T) {
	for _, tc := range []struct {
		name, artist string
	}{
		{"有共同演奏者", "Wiener Philharmoniker / Andris Nelsons"},
		{"仅作曲家同名", "Beethoven"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 三首曲目可验证点名的曲表回退，录音多数对应至少需要四首。
			e, r := nelsonsAlbum(3)
			e.Artist, e.GroupChangeSource = tc.artist, "manual"
			finder := &editionQueryFixture{
				b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{r.ID: r}},
				byCatalog:     editionPage(),
			}
			byTrack := make(map[string]sources.FingerprintRecording, len(e.Tracks))
			for i, track := range e.Tracks {
				byTrack[track.ID] = sources.FingerprintRecording{
					ID:       r.Media[0].Tracks[i].RecordingID,
					Releases: []sources.FingerprintRelease{{ID: r.ID, TrackCount: len(e.Tracks), MediumCount: 1, Title: r.Title}},
				}
			}
			fingerprint := &FingerprintStep{
				Prints: b3Prints(func(string) FingerprintStatus { return FingerprintOK }),
				Finder: b3FingerprintFinder(func(id string) ([]sources.FingerprintMatch, error) {
					return []sources.FingerprintMatch{{Score: .99, Recordings: []sources.FingerprintRecording{byTrack[id]}}}, nil
				}),
			}
			background, err := MatchWithFingerprint(t.Context(), e, finder, finder, fingerprint)
			if err != nil {
				t.Fatal(err)
			}
			if background.Method != "acoustid" || len(background.Snapshot.RecordingIDs) != len(e.Tracks) {
				t.Fatalf("后台应逐首取得声纹证据，实际方法 %q，录音依据 %v", background.Method, background.Snapshot.RecordingIDs)
			}

			manual, err := prepareSelectedWithFinder(t, e, r.ID, &finder.b3MatchFinder, background.Snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "仅作曲家同名" {
				// 点名组级回退更宽松是既有规则（8d193cae），共同艺人可以是作曲家。
				requireAlbumBlockedBy(t, background, "title_artist_mismatch")
				requireSelectedGroupPlan(t, manual, e.ID, r.Group.ID, "structure")
				return
			}
			wantSoftAlbumMatch(t, background, "release_group", r.Group.ID, "title_artist_mismatch", "catalog_mismatch")
			wantSoftAlbumMatch(t, manual.match, "release_group", r.Group.ID, background.AcceptedDifferences...)
			requireSelectedGroupPlan(t, manual, e.ID, background.GroupID, background.Rule)
		})
	}
}

func TestPrepareSelectedSupersetAlbum(t *testing.T) {
	for _, name := range []string{"扫描曲名吻合", "只有本地整理曲名吻合"} {
		t.Run(name, func(t *testing.T) {
			e, r := selectedSupersetAlbum()
			track := &e.Tracks[8]
			if name == "只有本地整理曲名吻合" {
				track.Title, track.LocalTitle = "扫描原文第九首", track.Title
				track.Authenticity = map[string]metadata.Authenticity{"title": metadata.Real}
			}
			plan, err := prepareSelectedRelease(t, e, r)
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "partial_superset")
			if !slices.Equal(plan.match.AcceptedDifferences, []string{"barcode_mismatch", "track_count"}) {
				t.Fatalf("应接受两个版本的条码和曲数差异，实际 %v", plan.match.AcceptedDifferences)
			}
			if len(plan.Changes)+len(plan.write.fields)+len(plan.write.tracks) != 0 {
				t.Fatalf("部分核对应保留本地字段，实际预览 %v，专辑字段 %v，曲目写入 %v", plan.Changes, plan.write.fields, plan.write.tracks)
			}
			if plan.write.evidence.Tracks[8].Title != track.Title || plan.item.InputDigest != ReleaseDigest(e) {
				t.Fatal("写入计划应保留原扫描曲名和证据摘要")
			}
		})
	}
}

func TestPrepareSelectedSupersetConflicts(t *testing.T) {
	for _, tc := range []struct {
		name, code, reason string
		messageParts       []string
		change             func(*catalog.CurationEvidence, sources.Release)
	}{
		{"中间插曲", "insufficient_corroboration", "track_title_mismatch",
			[]string{"第 1 碟第 9 首", "本地《合成插曲》", "外部《曲9》", "加曲只允许在末尾"},
			func(e *catalog.CurationEvidence, _ sources.Release) {
				for i := len(e.Tracks) - 1; i > 8; i-- {
					e.Tracks[i].Title = e.Tracks[i-1].Title
				}
				e.Tracks[8].Title = "合成插曲"
			}},
		{"错碟", "insufficient_corroboration", "position_conflict",
			[]string{"本地第 2 碟第 7 首《曲7》", "外部第 1 碟第 7 首《曲7》"},
			func(e *catalog.CurationEvidence, _ sources.Release) {
				e.Media = []int{1, 2}
				for i := 6; i < len(e.Tracks); i++ {
					e.Tracks[i].Disc = 2
				}
			}},
		{"录音标识冲突", "", "recording_tag_mismatch", nil,
			func(e *catalog.CurationEvidence, _ sources.Release) {
				e.Tracks[8].Identifiers["mb_recording"] = []string{"other-recording"}
			}},
		{"录音对应已抑制", "suppressed", "suppressed",
			[]string{"第 1 碟第 9 首《曲9》", "外部录音 rec9", "不再提出"},
			func(e *catalog.CurationEvidence, r sources.Release) {
				hash := sha256.Sum256([]byte("musicbrainz\x00" + r.Media[0].Tracks[8].RecordingID))
				e.Suppressions = []catalog.CurationSuppression{{
					TargetType: "track", TargetID: e.Tracks[8].ID, Subject: "external_link", ValueHash: hex.EncodeToString(hash[:]),
				}}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := selectedSupersetAlbum()
			tc.change(&e, r)
			plan, err := prepareSelectedRelease(t, e, r)
			if tc.code == "" {
				if err != nil || !slices.Contains(plan.match.AcceptedDifferences, tc.reason) {
					t.Fatalf("应在组级接受 %s，实际 %v，错误 %v", tc.reason, plan.match.AcceptedDifferences, err)
				}
				requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "partial_superset")
				return
			}
			status, code, message := operations.Problem(err)
			var failure *operations.Failure
			if status != http.StatusConflict || code != tc.code || !errors.As(err, &failure) {
				t.Fatalf("应拒绝为 409 / %s，实际 %d / %s，错误 %v", tc.code, status, code, err)
			}
			if !slices.Contains(strings.Split(failure.Details["conflicts"], ","), tc.reason) {
				t.Errorf("冲突详情应包含 %s，实际 %v", tc.reason, failure.Details)
			}
			for _, part := range tc.messageParts {
				if !strings.Contains(message, part) {
					t.Errorf("拒绝说明缺少 %q，实际 %q", part, message)
				}
			}
			if !reflect.DeepEqual(plan, MatchPlan{}) {
				t.Errorf("拒绝应返回空计划，实际 %+v", plan)
			}
		})
	}
}

func TestPrepareSelectedCompilationSubsetCredits(t *testing.T) {
	e, r := selectedSubsetAlbum(2, 4)
	e.Artist = "群星"
	r.Artists = []sources.Credit{{Name: "Various Artists", ArtistID: variousArtistsID}}
	for i, artist := range []string{"合成乐队甲", "合成乐队乙"} {
		e.Tracks[i].Artist = artist
		r.Media[0].Tracks[i].Artists = []sources.Credit{{Name: artist}}
	}
	plan, err := prepareSelectedRelease(t, e, r)
	if err != nil {
		t.Fatal(err)
	}
	requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "partial_subset")
}

func TestPrepareSelectedCompleteAlbumWithoutRecordingIDs(t *testing.T) {
	e, r := selectedSubsetAlbum(4, 4)
	e.GroupChangeSource = "manual"
	for i := range r.Media[0].Tracks {
		r.Media[0].Tracks[i].RecordingID = ""
	}
	plan, err := prepareSelectedRelease(t, e, r)
	if err != nil {
		t.Fatal(err)
	}
	requireSelectedGroupPlan(t, plan, e.ID, r.Group.ID, "structure")
}
