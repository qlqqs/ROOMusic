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
	"slices"
	"strings"
	"testing"
	"time"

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
	return prepareSelectedWithFinder(t, e, r.ID, finder)
}

func prepareSelectedWithFinder(t *testing.T, e catalog.CurationEvidence, id string, finder *b3MatchFinder) (MatchPlan, error) {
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
	selected := Candidate{ExternalID: id, Entity: "release", Source: "musicbrainz", Method: "model"}
	return matcher.prepareSelected(ctx, e, selected, matcher.fetchSelected(ctx, selected))
}

// 内存连接模拟已启用来源、没有原文快照、没有已有对应的本地发行组。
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

func (selectedSourceSettings) CheckNamedValue(value *driver.NamedValue) error {
	if _, ok := value.Value.([]string); ok {
		return nil
	}
	return driver.ErrSkip
}

func (selectedSourceSettings) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	switch {
	case strings.HasPrefix(query, "SELECT paused,enabled,"):
		return &selectedSettingsRow{false, false, nil, nil, "", int64(0), int64(272000), nil, int64(4), false, false, false, false, false, false, time.Time{}}, nil
	case strings.HasPrefix(query, "SELECT enabled FROM curation_source_settings"):
		return &selectedSettingsRow{true}, nil
	case query == "SELECT object_id::text FROM external_links WHERE source=$1 AND object_type=$2 AND external_id=$3 ORDER BY object_id":
		return &selectedSettingsRow{}, nil
	case strings.Contains(query, "FROM external_links WHERE object_type=$1 AND object_id=ANY($2::uuid[])"):
		return &selectedSettingsRow{}, nil
	case strings.HasPrefix(query, "SELECT NOT EXISTS(SELECT 1 FROM releases ") &&
		strings.Contains(query, "releases.group_id=$1::uuid AND releases.id<>$2::uuid"):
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
			manual, err := prepareSelectedWithFinder(t, e, r.ID, &f.b3MatchFinder)
			if err != nil {
				t.Fatal(err)
			}
			var audioTracks []sources.Track
			for i, medium := range r.Media {
				if i != tc.insert {
					audioTracks = append(audioTracks, medium.Tracks...)
				}
			}
			requireSelectedReleasePlan(t, manual, e.ID, r, testTrackPairs(e.Tracks, audioTracks))

			if !tc.video {
				if background.Level == "release" || slices.Contains(background.AcceptedDifferences, "video_media_absent") {
					t.Errorf("外部多一张音频碟时后台不得认到具体版本或记录视频碟差异，实际 %s/%s/%s，差异 %v",
						background.Status, background.Level, background.Rule, background.AcceptedDifferences)
				}
				if background.Status == "matched" && (background.Rule != "partial_subset" || background.Level != "release_group") {
					t.Errorf("外部多一张音频碟时后台应按 partial_subset 认到发行组，实际 %s/%s/%s",
						background.Status, background.Level, background.Rule)
				}
				return
			}
			if background.Method != tc.method {
				t.Fatalf("应通过 %q 命中，实际方法 %q，查询 %+v", tc.method, background.Method, f.queries)
			}
			verified := slices.ContainsFunc(background.Candidates, func(c Candidate) bool {
				return c.ExternalID == r.ID && c.Verification != nil && slices.Contains(c.Verification.AcceptedDifferences, "video_media_absent")
			})
			if background.Status != "matched" || background.Level != "release" ||
				background.Release == nil || background.Release.ID != r.ID || len(background.Pairs) != total ||
				background.reviewEdition() || background.MultipleEditions ||
				!slices.Equal(background.AcceptedDifferences, []string{"video_media_absent"}) || !verified {
				t.Errorf("后台应识别到具体版本并记录视频碟差异，实际 %s/%s，配对 %d，差异 %v，候选核对含差异=%t",
					background.Status, background.Level, len(background.Pairs), background.AcceptedDifferences, verified)
			}
			if !slices.Equal(manual.match.Pairs, background.Pairs) {
				t.Errorf("点名和后台的录音配对不同，点名 %v，后台 %v", manual.match.Pairs, background.Pairs)
			}
		})
	}
}

func testTrackPairs(local []catalog.CurationTrack, remote []sources.Track) []TrackPair {
	pairs := make([]TrackPair, len(local))
	for i, track := range local {
		pairs[i] = TrackPair{TrackID: track.ID, RecordingID: remote[i].RecordingID}
	}
	return pairs
}

func requireSelectedReleasePlan(t *testing.T, plan MatchPlan, releaseID string, remote sources.Release, pairs []TrackPair) {
	t.Helper()
	got := plan.match
	wantMatch(t, got, "matched")
	if got.Level != "release" || got.Rule != "selected" || got.GroupID != remote.Group.ID || got.Release == nil || got.Release.ID != remote.ID {
		t.Fatalf("应认到指定发行 %s 及其发行组 %s，实际 %s / %s，组 %q，版本 %+v", remote.ID, remote.Group.ID, got.Level, got.Rule, got.GroupID, got.Release)
	}
	if got.Verification != nil || got.reviewEdition() || got.MultipleEditions || len(got.AcceptedDifferences) != 0 ||
		len(got.Candidates) != 1 || got.Candidates[0].ExternalID != remote.ID || got.Candidates[0].Verification != nil {
		t.Fatalf("应只保留所选候选，实际候选 %+v，核对 %+v，差异 %v", got.Candidates, got.Verification, got.AcceptedDifferences)
	}
	if !slices.Equal(got.Pairs, pairs) {
		t.Fatalf("录音配对实际 %v，期望 %v", got.Pairs, pairs)
	}
	want := []curation.LinkIntent{{ObjectType: "release", ObjectID: releaseID, ExternalID: remote.ID, ExternalGroupID: remote.Group.ID}}
	for _, pair := range pairs {
		want = append(want, curation.LinkIntent{ObjectType: "track", ObjectID: pair.TrackID, ExternalID: pair.RecordingID})
	}
	links := slices.DeleteFunc(slices.Clone(plan.write.links.Links), func(link curation.LinkIntent) bool {
		return link.ObjectType == "release_group"
	})
	if !plan.write.links.RequireAll || !slices.Equal(links, want) {
		t.Fatalf("全部写入的对应计划实际 %v，期望 %v", plan.write.links, want)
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
			manual, err := prepareSelectedWithFinder(t, e, r.ID, &f.b3MatchFinder)
			if err != nil {
				t.Fatal(err)
			}
			wantSoftAlbumMatch(t, background, "release", r.ID, "isrc_mismatch")
			if background.reviewEdition() || background.MultipleEditions || len(background.Pairs) != len(e.Tracks) {
				t.Fatalf("后台应完整配对且无版本存疑，实际 %+v", background)
			}
			requireSelectedReleasePlan(t, manual, e.ID, r, testTrackPairs(e.Tracks, r.Media[0].Tracks))
			if !slices.Equal(manual.match.Pairs, background.Pairs) {
				t.Fatalf("点名和后台的配对不同，点名 %v，后台 %v", manual.match.Pairs, background.Pairs)
			}
		})
	}

	t.Run("录音码差异阻止后台识别时仍可点名发行", func(t *testing.T) {
		e, r := numberedAlbumWithISRCDisagreements()
		// 只保留两首有差异的本地 ISRC，其中一首的曲名也不同。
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
		requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(e.Tracks, r.Media[0].Tracks))
	})
}

func TestAlbumSampledRecordingNamesAndSelectedRelease(t *testing.T) {
	for _, tc := range []struct {
		name, artist string
		tracks       int
		sampleIDs    []string
	}{
		{"有共同演奏者", "Wiener Philharmoniker / Andris Nelsons", 44, []string{"local1", "local15", "local30", "local44"}},
		{"仅作曲家同名", "Beethoven", 3, []string{"local1", "local2", "local3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, r := nelsonsAlbum(tc.tracks)
			e.AlbumArtist, e.GroupChangeSource = tc.artist, "manual"
			background, _ := matchRecordingNamesByFingerprint(t, e, r)
			if background.Method != "acoustid" || len(background.Snapshot.RecordingIDs) != len(tc.sampleIDs) {
				t.Fatalf("后台应逐首取得声纹证据，实际方法 %q，录音依据 %v", background.Method, background.Snapshot.RecordingIDs)
			}
			for _, id := range tc.sampleIDs {
				if len(background.Snapshot.RecordingIDs[id]) != 1 {
					t.Errorf("曲目 %s 应有一条声纹录音结果，实际 %v", id, background.Snapshot.RecordingIDs[id])
				}
			}

			if tc.name == "仅作曲家同名" {
				requireAlbumBlockedBy(t, background, "title_artist_mismatch")
			} else {
				wantSoftAlbumMatch(t, background, "release_group", r.Group.ID, "title_artist_mismatch", "catalog_mismatch")
			}
			manual, err := prepareSelectedRelease(t, e, r)
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedReleasePlan(t, manual, e.ID, r, testTrackPairs(e.Tracks, r.Media[0].Tracks))
		})
	}
}

func matchRecordingNamesByFingerprint(t *testing.T, e catalog.CurationEvidence, r sources.Release) (MatchResult, *editionQueryFixture) {
	t.Helper()
	finder := &editionQueryFixture{
		b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{r.ID: r}},
		byCatalog:     editionPage(),
	}
	byTrack := make(map[string]sources.FingerprintRecording, len(e.Tracks))
	for _, track := range e.Tracks {
		byTrack[track.ID] = sources.FingerprintRecording{
			ID:       r.Media[track.Disc-1].Tracks[track.Position-1].RecordingID,
			Releases: []sources.FingerprintRelease{{ID: r.ID, TrackCount: len(e.Tracks), MediumCount: len(r.Media), Title: r.Title}},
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
	return background, finder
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
			requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(e.Tracks[:12], r.Media[0].Tracks))
			if plan.write.evidence.Tracks[8].Title != track.Title || plan.item.InputDigest != ReleaseDigest(e) {
				t.Fatal("写入计划应保留原扫描曲名和证据摘要")
			}
		})
	}
}

func TestPrepareSelectedSupersetWithConflictingEvidence(t *testing.T) {
	for _, name := range []string{"中间插曲", "错碟", "录音标识冲突"} {
		t.Run(name, func(t *testing.T) {
			e, r := selectedSupersetAlbum()
			local := slices.Clone(e.Tracks[:12])
			switch name {
			case "中间插曲":
				for i := len(e.Tracks) - 1; i > 8; i-- {
					e.Tracks[i].Title = e.Tracks[i-1].Title
				}
				e.Tracks[8].Title = "合成插曲"
				local = slices.Delete(slices.Clone(e.Tracks), 8, 9)
			case "错碟":
				e.Media = []int{1, 2}
				for i := 6; i < len(e.Tracks); i++ {
					e.Tracks[i].Disc = 2
				}
			case "录音标识冲突":
				e.Tracks[8].Identifiers["mb_recording"] = []string{"other-recording"}
			}
			plan, err := prepareSelectedRelease(t, e, r)
			if err != nil {
				t.Fatal(err)
			}
			requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(local, r.Media[0].Tracks))
		})
	}
}

func TestPrepareSelectedSupersetRejectsSuppressedRecording(t *testing.T) {
	e, r := selectedSupersetAlbum()
	hash := sha256.Sum256([]byte("musicbrainz\x00" + r.Media[0].Tracks[8].RecordingID))
	e.Suppressions = []catalog.CurationSuppression{{
		TargetType: "track", TargetID: e.Tracks[8].ID, Subject: "external_link", ValueHash: hex.EncodeToString(hash[:]),
	}}
	_, err := prepareSelectedRelease(t, e, r)
	failure := requireSelectedRejection(t, err, "suppressed")
	if failure.Details["conflicts"] != "suppressed" {
		t.Errorf("冲突详情应标明抑制，实际 %v", failure.Details)
	}
	for _, part := range []string{"第 1 碟第 9 首《曲9》", "外部录音 rec9", "对应已忽略", "取消忽略"} {
		if !strings.Contains(failure.Message.Zh, part) {
			t.Errorf("拒绝说明缺少 %q，实际 %q", part, failure.Message.Zh)
		}
	}
}

func requireSelectedRejection(t *testing.T, err error, code string) *operations.Failure {
	t.Helper()
	status, got, _ := operations.Problem(err)
	var failure *operations.Failure
	if status != http.StatusConflict || got != code || !errors.As(err, &failure) {
		t.Fatalf("应拒绝为 409 / %s，实际 %d / %s，错误 %v", code, status, got, err)
	}
	return failure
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
	requireSelectedReleasePlan(t, plan, e.ID, r, testTrackPairs(e.Tracks, r.Media[0].Tracks))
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
	requireSelectedReleasePlan(t, plan, e.ID, r, nil)
}
