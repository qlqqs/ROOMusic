package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type conflictEvidenceTarget struct {
	ReleaseID      string
	Choice         curation.MatchChoice
	CandidateCount int
}

func seedConflictEvidence(t *testing.T, f *curationFixture) []conflictEvidenceTarget {
	t.Helper()
	var targets []conflictEvidenceTarget
	for album, count := range []int{2, 33, 21, 12} {
		title := fmt.Sprintf("合成冲突专辑 %d", album+1)
		local, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: title, artist: "合成艺人", tracks: []string{"present", "present"}})
		snapshot := uuid.New()
		group := sources.Group{ID: uuid.New(), Title: title}
		var candidates []program.Candidate
		for edition := range count {
			id := uuid.New()
			release := sources.Release{ID: id, Title: title, Complete: true, Group: group, Country: "HK", Barcode: fmt.Sprintf("065432100%04d", edition)}
			for disc := 1; disc <= 2; disc++ {
				medium := sources.Medium{Format: "CD", Position: disc, TrackCount: 32}
				for pos := 1; pos <= medium.TrackCount; pos++ {
					length := int64(180000 + pos)
					medium.Tracks = append(medium.Tracks, sources.Track{Position: pos, ID: uuid.New(),
						Title: fmt.Sprintf("样本 %02d-%02d", disc, pos), LengthMS: &length, RecordingID: uuid.New(),
						ISRCs: []string{fmt.Sprintf("SYN0000%02d%03d", disc, pos)}})
				}
				release.Media = append(release.Media, medium)
			}
			candidates = append(candidates, program.Candidate{Entity: "release", ExternalID: id, ReleaseGroupID: group.ID,
				Title: title, Artist: "合成艺人", Source: "musicbrainz", Method: "isrc", Country: release.Country,
				TrackCount: 64, Barcode: release.Barcode, CatalogNumbers: []string{"SYNTH-CD"}, Medium: []string{"CD"},
				Release: &release, Conflicts: []string{"track_count"}})
		}
		candidates[0].Verification = &program.MatchVerification{
			Differences: []program.DurationDifference{{Disc: 2, Position: 2, DifferenceMS: -1530}},
		}
		raw, err := json.Marshal(candidates)
		requireCurationOK(t, err)
		requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), f.application.database, local, curation.ReleaseMatchResult{
			Source: "musicbrainz", Status: "conflict", SnapshotID: snapshot, Candidates: raw, Conflicts: []string{"track_count"},
		}))
		targets = append(targets, conflictEvidenceTarget{local, curation.MatchChoice{Source: "musicbrainz", SnapshotID: snapshot, ExternalID: candidates[0].ExternalID}, count})
	}
	return targets
}

func TestPostgreSQLCurationMatchCandidateEvidence(t *testing.T) {
	f := newCurationFixture(t)
	targets := seedConflictEvidence(t, f)
	app := f.application
	page := app.request(t, http.MethodGet, curationBase+"/conflicts?page=1&page_size=10", nil, &f.admin, nil)
	if page.Code != http.StatusOK || page.Body.Len() >= tool.DefaultMaxOutputBytes {
		t.Fatalf("冲突简表 HTTP %d，%d 字节", page.Code, page.Body.Len())
	}
	var list struct {
		Items []struct {
			ReleaseID  string `json:"release_id"`
			SnapshotID string `json:"snapshot_id"`
			Candidates []program.Candidate
			Local      struct {
				Tracks json.RawMessage
				Discs  []struct {
					Count int `json:"track_count"`
				}
			}
		}
	}
	requireCurationOK(t, json.Unmarshal(page.Body.Bytes(), &list))
	if len(list.Items) != len(targets) {
		t.Fatalf("冲突页返回 %d 张发行", len(list.Items))
	}
	for _, target := range targets {
		found := false
		for _, row := range list.Items {
			if row.ReleaseID != target.ReleaseID {
				continue
			}
			found = true
			if row.SnapshotID != target.Choice.SnapshotID || len(row.Candidates) != target.CandidateCount || len(row.Local.Tracks) > 0 || len(row.Local.Discs) != 1 || row.Local.Discs[0].Count != 2 {
				t.Fatalf("发行 %s 的候选数、本地碟摘要或快照错误", target.ReleaseID)
			}
			ids := make(map[string]bool)
			for _, c := range row.Candidates {
				if !uuid.Valid(c.ExternalID) || ids[c.ExternalID] || c.Release != nil || c.TrackCount != 64 || c.Barcode == "" {
					t.Fatalf("候选索引丢失识别字段或展开了曲目：%s", c.ExternalID)
				}
				ids[c.ExternalID] = true
			}
		}
		if !found {
			t.Fatalf("遗漏发行 %s", target.ReleaseID)
		}
	}

	a := targets[0]
	path := curationBase + "/releases/" + a.ReleaseID + "/match-candidates/" + a.Choice.ExternalID
	query := "?source=musicbrainz&snapshot_id=" + a.Choice.SnapshotID
	var evidence curation.CandidateEvidence
	upperPath := curationBase + "/releases/" + strings.ToUpper(a.ReleaseID) + "/match-candidates/" + strings.ToUpper(a.Choice.ExternalID)
	getJSON(t, app, &f.admin, upperPath+"?source=musicbrainz&snapshot_id="+strings.ToUpper(a.Choice.SnapshotID)+"&disc=2&page=2&page_size=1", &evidence)
	if evidence.ReleaseID != a.ReleaseID || evidence.ExternalID != a.Choice.ExternalID || evidence.TracklistStatus != "complete" ||
		evidence.Pagination.Total != 32 || len(evidence.Discs) != 2 || len(evidence.Items) != 1 ||
		evidence.Items[0].Title != "样本 02-02" || evidence.Items[0].Disc != 2 || len(evidence.Items[0].ISRCs) != 1 || evidence.Items[0].LengthMS == nil ||
		evidence.Items[0].DifferenceMS == nil || *evidence.Items[0].DifferenceMS != -1530 {
		t.Fatalf("指定碟和页没有返回已存曲目：%+v", evidence)
	}
	if r := app.request(t, http.MethodGet, path+query, nil, &f.ordinary, nil); r.Code != http.StatusForbidden {
		t.Fatalf("成员读取候选返回 %d", r.Code)
	}
	requireAPIError(t, app.request(t, http.MethodGet, path+"?source=musicbrainz&snapshot_id="+uuid.New(), nil, &f.admin, nil), http.StatusConflict, "item_stale")
	other := curationBase + "/releases/" + a.ReleaseID + "/match-candidates/" + targets[1].Choice.ExternalID
	requireAPIError(t, app.request(t, http.MethodGet, other+query, nil, &f.admin, nil), http.StatusNotFound, "not_found")
	requireAPIError(t, app.request(t, http.MethodGet, path+query+"&disc=0", nil, &f.admin, nil), http.StatusBadRequest, "invalid_input")

	for _, tc := range []struct {
		status  string
		release *sources.Release
	}{
		{"partial", &sources.Release{Media: []sources.Medium{{Position: 1, TrackCount: 2, Tracks: []sources.Track{{Title: "仅查到这一首", Position: 1}}}}}},
		{"unavailable", nil},
	} {
		choice := curation.MatchChoice{Source: "musicbrainz", SnapshotID: uuid.New(), ExternalID: uuid.New()}
		raw, err := json.Marshal([]map[string]any{{"source": choice.Source, "entity": "release", "external_id": choice.ExternalID, "release": tc.release, "recording": nil, "verification": nil}})
		requireCurationOK(t, err)
		requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, a.ReleaseID, curation.ReleaseMatchResult{Source: choice.Source, SnapshotID: choice.SnapshotID, Status: "conflict", Candidates: raw}))
		var older curation.CandidateEvidence
		getJSON(t, app, &f.admin, curationBase+"/releases/"+a.ReleaseID+"/match-candidates/"+choice.ExternalID+"?source=musicbrainz&snapshot_id="+choice.SnapshotID, &older)
		if older.TracklistStatus != tc.status || older.Items == nil || older.SnapshotID != choice.SnapshotID {
			t.Fatalf("快照中残缺或缺少曲表时返回 %+v", older)
		}
	}
	requireAPIError(t, app.request(t, http.MethodGet, path+query, nil, &f.admin, nil), http.StatusConflict, "item_stale")

	recording := program.Candidate{Source: "musicbrainz", Entity: "recording", ExternalID: uuid.New(),
		Verification: &program.MatchVerification{Differences: []program.DurationDifference{{Disc: 1, Position: 1, DifferenceMS: 12700}}}}
	raw, err := json.Marshal([]program.Candidate{recording})
	requireCurationOK(t, err)
	snapshot := uuid.New()
	requireCurationOK(t, curation.SaveReleaseMatchResult(t.Context(), app.database, a.ReleaseID, curation.ReleaseMatchResult{
		Source: recording.Source, SnapshotID: snapshot, Status: "conflict", Candidates: raw,
	}))
	var single curation.CandidateEvidence
	getJSON(t, app, &f.admin, curationBase+"/releases/"+a.ReleaseID+"/match-candidates/"+recording.ExternalID+"?source=musicbrainz&snapshot_id="+snapshot, &single)
	var comparison program.MatchVerification
	requireCurationOK(t, json.Unmarshal(single.Verification, &comparison))
	if len(comparison.Differences) != 1 || comparison.Differences[0].DifferenceMS != 12700 {
		t.Fatalf("单曲候选的录音时长差丢失：%s", single.Verification)
	}
}
