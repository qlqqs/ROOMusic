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
	matcher := NewModelMatcher(nil, nil, gate)
	ctx := curation.WithManualSourceActor(t.Context(), "admin")
	return matcher.prepareSelected(ctx, e, Candidate{ExternalID: id, Entity: "release", Source: "musicbrainz", Method: "model"}, snapshot, true)
}

// 内存连接只提供来源闸门读取的设置，任何其他查询或写入都会报错。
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
	default:
		return nil, fmt.Errorf("内存连接不支持该查询 %q", query)
	}
}

type selectedSettingsRow []driver.Value

func (r *selectedSettingsRow) Columns() []string { return make([]string, len(*r)) }
func (*selectedSettingsRow) Close() error        { return nil }
func (r *selectedSettingsRow) Next(dest []driver.Value) error {
	if *r == nil {
		return io.EOF
	}
	copy(dest, *r)
	*r = nil
	return nil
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
