package app

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLExternalMatchSuperset(t *testing.T) {
	sample := stewardMatchAlbum("合成末尾加曲专辑", 13)
	sample.Local.Tags = map[string]string{"BARCODE": "987654321098"}
	remote := &sample.External.Releases[0]
	remote.Barcode, remote.Tracks = "123456789012", remote.Tracks[:12]
	f := newStewardMatchFixture(t, []metricSample{sample}, nil)
	ctx, app := t.Context(), f.application
	release := stewardMatchScan(t, app, sample).ids[0]
	evidence, err := f.writer.LoadCurationEvidence(ctx, []string{release})
	requireCurationOK(t, err)
	e := evidence[release]
	if len(e.Tracks) != 13 || !slices.Equal(e.Barcodes, []string{sample.Local.Tags["BARCODE"]}) {
		t.Fatalf("扫描应保留 13 首曲目和本地条码，实际 %d 首，条码 %v", len(e.Tracks), e.Barcodes)
	}

	checkedAt := time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)
	due := checkedAt.Add(90 * 24 * time.Hour)
	requireCurationOK(t, curation.SaveWorkState(ctx, app.database, curation.WorkState{
		Subject: "release", TargetID: release, Status: "conflict", InputDigest: program.ReleaseDigest(e),
		FileDigest: e.FileDigest, RuleVersion: program.MatchRuleVersion, MatchRuleVersion: program.MatchRuleVersion,
		NextAttemptAt: &due, Result: json.RawMessage(`{"conflicts":["track_count","barcode_mismatch"]}`),
	}))
	candidates, err := json.Marshal([]program.Candidate{{
		Source: "musicbrainz", Method: "search", Entity: "release", ExternalID: remote.ID,
		ReleaseGroupID: remote.Group, Title: remote.Title, TrackCount: len(remote.Tracks),
	}})
	requireCurationOK(t, err)
	requireCurationOK(t, curation.SaveReleaseMatchResult(ctx, app.database, release, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "conflict", CheckedAt: &checkedAt, SnapshotID: uuid.New(),
		Reason: "track_count", Conflicts: []string{"track_count", "barcode_mismatch"}, Candidates: candidates,
	}))
	readConflict := func() string {
		t.Helper()
		return programString(t, app, `SELECT to_jsonb(m)::text FROM curation_release_match_results m
 WHERE release_id=$1 AND source='musicbrainz'`, release)
	}
	before := f.snapshot(t)
	conflict := readConflict()
	previous := b3WorkState(t, app, "release", release)
	path := curationBase + "/releases/" + release + "/external-match"
	input := map[string]string{"entity": "release", "mbid": remote.ID}
	response := app.request(t, http.MethodPost, path+"/preview", input, &f.admin, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("预览返回 %d：%s", response.Code, response.Body)
	}
	var preview curation.ExternalMatchPreview
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &preview))
	if preview.Level != "release_group" || preview.MatchedMBID != remote.Group || preview.Edition.TrackCount != 12 || len(preview.Changes) != 0 {
		t.Fatalf("预览应只认到所选 12 曲版本的发行组，字段改动为零，实际 %+v", preview)
	}
	if f.snapshot(t) != before {
		t.Fatal("预览改动了数据库状态")
	}

	key := uuid.New()
	apply := func() curation.ExternalMatchResult {
		t.Helper()
		r := app.request(t, http.MethodPost, path, input, &f.admin, idempotencyHeader(key))
		if r.Code != http.StatusOK {
			t.Fatalf("执行返回 %d：%s", r.Code, r.Body)
		}
		var result curation.ExternalMatchResult
		requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &result))
		return result
	}
	result := apply()
	if result.Level != preview.Level || result.MatchedMBID != preview.MatchedMBID || !uuid.Valid(result.OperationID) ||
		!slices.Equal(result.OperationIDs, []string{result.OperationID}) {
		t.Fatalf("执行应与预览一致并只产生一条操作，实际 %+v", result)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links`)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM external_links WHERE source='musicbrainz' AND object_type='release_group_match'
 AND object_id=$1 AND external_id=$2 AND operation_id=$3`, release, remote.Group, result.OperationID)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_automatic_values WHERE release_id=$1`, release)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz'
 AND status='matched' AND accepted_differences=ARRAY['barcode_mismatch']`, release)
	state := b3WorkState(t, app, "release", release)
	var match program.MatchResult
	requireCurationOK(t, json.Unmarshal(state.Result, &match))
	if state.Status != "matched" || match.Level != "release_group" || match.Rule != "partial_superset" {
		t.Fatalf("工作状态应保存 matched / release_group / partial_superset，实际 %s / %s / %s", state.Status, match.Level, match.Rule)
	}
	after := f.snapshot(t)
	if replay := apply(); !reflect.DeepEqual(replay, result) || f.snapshot(t) != after {
		t.Fatalf("同键重放应保留收据及数据库状态，首次 %+v，重放 %+v", result, replay)
	}

	f.undo(t, result.OperationID)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links`)
	if got := readConflict(); got != conflict {
		t.Fatalf("撤销应恢复原冲突快照，期望 %s，实际 %s", conflict, got)
	}
	restored := b3WorkState(t, app, "release", release)
	if restored.Status != "conflict" || restored.FileDigest != previous.FileDigest || restored.InputDigest != previous.InputDigest ||
		string(restored.Result) != string(previous.Result) || restored.NextAttemptAt == nil || !restored.NextAttemptAt.Equal(due) {
		t.Fatalf("撤销应恢复原冲突的工作状态、依据和重查时间，实际 %+v", restored)
	}
}
