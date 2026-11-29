package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func assertMatchCandidateProjection(t *testing.T, app *integrationTestApplication, releaseID, collection string, response *httptest.ResponseRecorder, count int) curation.ReleaseMatchResult {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("候选读取返回 HTTP %d：%s", response.Code, response.Body)
	}
	var rows []json.RawMessage
	var envelope map[string]json.RawMessage
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &envelope))
	requireCurationOK(t, json.Unmarshal(envelope[collection], &rows))
	var result curation.ReleaseMatchResult
	found := false
	for _, raw := range rows {
		if collection == "items" {
			var item struct {
				ReleaseID string `json:"release_id"`
			}
			requireCurationOK(t, json.Unmarshal(raw, &item))
			if item.ReleaseID != releaseID {
				continue
			}
		}
		requireCurationOK(t, json.Unmarshal(raw, &result))
		found = true
		break
	}
	if !found {
		t.Fatalf("%s 中没有发行 %s 的识别结果：%s", collection, releaseID, response.Body)
	}
	if count == 0 && string(result.Candidates) != "[]" {
		t.Fatalf("%s 的空候选应为 []，得到 %s", collection, result.Candidates)
	}
	var storedJSON []byte
	requireCurationOK(t, app.database.QueryRowContext(t.Context(), `SELECT candidates FROM curation_release_match_results
		WHERE release_id=$1 AND source=$2`, releaseID, result.Source).Scan(&storedJSON))
	var stored, visible []map[string]any
	requireCurationOK(t, json.Unmarshal(storedJSON, &stored))
	requireCurationOK(t, json.Unmarshal(result.Candidates, &visible))
	if len(stored) != count || len(visible) != count {
		t.Fatalf("%s 候选数为 %d，存储 %d，期望 %d", collection, len(visible), len(stored), count)
	}
	keys := []string{"source", "entity", "external_id", "title", "artist", "release_group_id", "date", "country",
		"barcode", "catalog_numbers", "method", "status", "track_count"}
	for i, candidate := range visible {
		if len(candidate) != len(keys) {
			t.Fatalf("%s 候选 %d 字段数为 %d，期望 %d：%v", collection, i, len(candidate), len(keys), candidate)
		}
		for _, key := range keys {
			got, ok := candidate[key]
			if !ok || !reflect.DeepEqual(got, stored[i][key]) {
				t.Fatalf("%s 候选 %d 字段 %q 实际为 %v，存储值为 %v", collection, i, key, got, stored[i][key])
			}
		}
	}
	return result
}

type sampleGroupSource struct {
	*programSource
	groups   map[string][]sources.ReleaseGroupSummary
	editions map[string][]sources.Release
}

func (s *sampleGroupSource) SearchReleasePage(_ context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	if len(s.groups[q.Title]) == 0 {
		return curation.ReleasePage{PageInfo: curation.PageInfo{Complete: true}}, nil
	}
	count, offset := 301, q.Offset
	rows := make([]sources.Release, 100)
	for i := range rows {
		rows[i].ID = fmt.Sprintf("70000000-0000-4000-8000-%012d", offset+i+1)
	}
	return curation.ReleasePage{Items: rows, PageInfo: curation.PageInfo{Count: &count, Offset: &offset, Limit: 100, Returned: len(rows)}}, nil
}

func (s *sampleGroupSource) SearchReleaseGroupPage(_ context.Context, q curation.ReleaseGroupSearch) (curation.ReleaseGroupPage, error) {
	rows := s.groups[q.Title]
	count, offset := len(rows), 0
	return curation.ReleaseGroupPage{Items: rows, PageInfo: curation.PageInfo{Count: &count, Offset: &offset, Limit: 100, Returned: count, Complete: true}}, nil
}

func (s *sampleGroupSource) ReleaseGroupDetails(_ context.Context, id string) (curation.ReleaseGroupDetails, error) {
	return curation.ReleaseGroupDetails{ID: id, Editions: s.editions[id], Complete: true}, nil
}

func recordReleaseGroupFallbackSamples(t *testing.T, samples *apiSampleRecorder) {
	t.Helper()
	f := newProgramFixture(t)
	app := f.application
	samples.forbid(f.admin.token)
	mustExec(t, app, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, f.a)
	source := &sampleGroupSource{programSource: f.source, groups: map[string][]sources.ReleaseGroupSummary{}, editions: map[string][]sources.Release{}}
	f.gate = curation.NewSources(app.database, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: source, Recordings: source,
	}).WithScanCheck(f.scanCheck)
	const artist = "合成乐队"
	const tracks = 5
	create := func(title string, editionsByGroup ...int) string {
		t.Helper()
		id, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{
			title: title, artist: artist, tracks: slices.Repeat([]string{"present"}, tracks), year: 2021,
		})
		mustExec(t, app, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
		refreshFixtureLayers(t, app, id)
		for _, editions := range editionsByGroup {
			group := sources.Group{ID: uuid.New(), Title: title, FirstReleaseDate: "2021-01-02"}
			credit := []sources.Credit{{Name: artist}}
			source.groups[title] = append(source.groups[title], sources.ReleaseGroupSummary{ID: group.ID, Title: title, Artists: credit})
			for i := range editions {
				r := sources.Release{ID: uuid.New(), Title: title, Group: group, Artists: credit, Date: "2021-01-02",
					Media: []sources.Medium{{Position: 1, TrackCount: tracks, Format: "CD"}}}
				source.editions[group.ID] = append(source.editions[group.ID], r)
				if i < 2 && len(editionsByGroup) == 1 {
					r.Complete = true
					length := int64(100000)
					r.Media = slices.Clone(r.Media)
					for j := range tracks {
						r.Media[0].Tracks = append(r.Media[0].Tracks, sources.Track{
							ID: uuid.New(), Title: fmt.Sprintf("%s track %d", title, j+1),
							Position: j + 1, RecordingID: uuid.New(), LengthMS: &length,
						})
					}
					source.releases[r.ID] = r
				}
			}
		}
		return id
	}

	const conflictTitle, matchedTitle = "合成同名双组专辑", "合成多版本专辑"
	conflictID, matchedID := create(conflictTitle, 57, 53), create(matchedTitle, 150)
	f.enable(t)
	f.run(t)
	f.assertRelease(t, conflictID, "conflict", "search")
	f.assertRelease(t, matchedID, "matched", "search")
	if count := f.source.callCount("ReleaseByID"); count != 2 {
		t.Fatalf("只有单组应读取两版详情，实际读取 %d 次", count)
	}
	f.assertCount(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND level='release_group'
		AND version_uncertain`, matchedID)

	read := func(id, name string) curation.ReleaseMatchResult {
		t.Helper()
		r := app.request(t, http.MethodGet, curationBase+"/releases/"+id+"/match-results", nil, &f.admin, nil)
		samples.record("curation/"+name, r, http.StatusOK)
		var body struct {
			Results []curation.ReleaseMatchResult `json:"results"`
		}
		requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &body))
		if len(body.Results) != 1 || body.Results[0].FoundViaHint {
			t.Fatalf("发行组路径应有一条程序识别结论，得到 %s", r.Body)
		}
		return body.Results[0]
	}

	conflict := read(conflictID, "match-results-release-group-conflict")
	if conflict.Status != "conflict" || conflict.Reason != "ambiguous_editions" ||
		!slices.Equal(conflict.Conflicts, []string{"ambiguous_editions"}) || !uuid.Valid(conflict.SnapshotID) {
		t.Fatalf("发行组冲突响应 = %+v", conflict)
	}
	var display []program.Candidate
	requireCurationOK(t, json.Unmarshal(conflict.Candidates, &display))
	if len(display) != 50 {
		t.Fatalf("持久化后的接口候选有 %d 条，期望 50", len(display))
	}
	for i, c := range display {
		group := source.groups[conflictTitle][i%2]
		wantID := source.editions[group.ID][i/2].ID
		if c.ReleaseGroupID != group.ID || c.ExternalID != wantID || c.Method != "search" {
			t.Fatalf("候选 %d 应按发行组轮流取，得到 %s/%s", i, c.ReleaseGroupID, c.ExternalID)
		}
	}
	if matched := read(matchedID, "match-results-release-group-matched"); matched.Status != "matched" || len(matched.Conflicts) != 0 {
		t.Fatalf("组级匹配响应 = %+v", matched)
	}
	var open struct {
		Items      []json.RawMessage
		Pagination struct{ Total int }
	}
	getJSON(t, app, &f.admin, curationBase+"/conflicts", &open)
	if open.Items == nil || len(open.Items) != 0 || open.Pagination.Total != 0 {
		t.Fatalf("无版本标识的发行组冲突不应进入待处理：%+v", open)
	}

	classifications := app.request(t, http.MethodGet, curationBase+"/classifications", nil, &f.admin, nil)
	samples.record("curation/classifications", classifications, http.StatusOK)
	var body curation.Classifications
	requireCurationOK(t, json.Unmarshal(classifications.Body.Bytes(), &body))
	if body.Versions.LocalRule != program.LocalRuleVersion || body.Versions.ExternalMatchRule != program.MatchRuleVersion || body.Releases.Total != 2 {
		t.Fatalf("本地分类响应缺少规则版本或发行数，得到 %s", classifications.Body)
	}
	mustExec(t, app, `UPDATE releases SET catalog_number='SYN-GROUP' WHERE id=$1`, conflictID)
	refreshFixtureLayers(t, app, conflictID)
	list := app.request(t, http.MethodGet, curationBase+"/conflicts", nil, &f.admin, nil)
	assertMatchCandidateProjection(t, app, conflictID, "items", list, 50)
}
