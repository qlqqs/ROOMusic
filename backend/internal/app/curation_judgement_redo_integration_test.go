package app

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type judgementRedoRow struct {
	id, kind, target, candidate, status, resolution, route string
	pair                                                   string
	members                                                []string
	ruleVersion                                            int16
}

func (row judgementRedoRow) insert(t *testing.T, f *curationFixture, createdAt time.Time) {
	t.Helper()
	evidence := map[string]any{"release_id": row.target}
	candidates := []map[string]string{}
	const digest = "current-identity"
	switch row.kind {
	case "verify_name":
		evidence["field"] = "title"
		mustExec(t, f.application, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,identity_digest)
			VALUES('release',$1,$2,'synthetic','matched',$3) ON CONFLICT(subject,target_id) DO NOTHING`, row.target, program.StoredRuleVersion, digest)
	case "verify_artist_credit", "verify_artist_merge":
		evidence["pair_low"], evidence["pair_high"] = row.pair+"-a", row.pair+"-b"
	case "release_merge":
		candidates = append(candidates, map[string]string{"release_id": row.candidate})
	case "local_cleanup":
		evidence["release_ids"] = row.members
	}
	rawEvidence, err := json.Marshal(evidence)
	requireCurationOK(t, err)
	rawCandidates, err := json.Marshal(candidates)
	requireCurationOK(t, err)
	mustExec(t, f.application, `INSERT INTO curation_pending_items
		(id,target_type,target_id,kind,status,resolution,route,rule_version,input_digest,identity_digest,evidence,candidates,created_at,resolved_at)
		VALUES($1,'release',$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7,'synthetic',$8,$9,$10,$11,
			CASE WHEN $4='resolved' THEN $11::timestamptz END)`,
		row.id, row.target, row.kind, row.status, row.resolution, row.route, row.ruleVersion, digest, rawEvidence, rawCandidates, createdAt)
}

func TestPostgreSQLCurationRedoUnsettled(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	at := time.Date(2026, 1, 5, 8, 30, 0, 0, time.UTC)
	newRelease := func(title string) string {
		t.Helper()
		id, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: title, artist: "合成重判艺人", tracks: []string{"present"}})
		return id
	}
	newRow := func(kind, status, resolution string) judgementRedoRow {
		t.Helper()
		row := judgementRedoRow{
			id: uuid.New(), kind: kind, status: status, resolution: resolution, ruleVersion: program.StoredRuleVersion,
			target: newRelease(kind + " " + status + " " + resolution),
		}
		switch kind {
		case "verify_artist_credit", "verify_artist_merge":
			row.pair = row.id
		case "local_cleanup":
			row.ruleVersion = curation.LocalRuleVersion
			row.members = []string{row.target}
		case "release_merge":
			row.candidate = newRelease("合成并入候选 " + status + " " + resolution)
		}
		return row
	}
	type expectation struct {
		label, reopenedStatus string
		row                   judgementRedoRow
	}
	var expected []expectation
	save := func(label string, row judgementRedoRow, createdAt time.Time, reopenedStatus string) {
		t.Helper()
		row.insert(t, f, createdAt)
		expected = append(expected, expectation{label, reopenedStatus, row})
	}
	var firstRedoID string
	for i, tc := range []struct{ kind, otherResolution string }{
		{"verify_name", "model_verified"},
		{"verify_artist_credit", "model_verified"},
		{"verify_artist_merge", "different"},
		{"release_merge", "model_merged"},
		{"local_cleanup", "local_cleanup"},
	} {
		created := at.Add(time.Duration(i) * time.Hour)
		shelved := newRow(tc.kind, "shelved", "")
		reopenedStatus := "waiting_model"
		if tc.kind == "verify_artist_credit" {
			shelved.route = "web"
			reopenedStatus = "waiting_route"
		}
		if tc.kind == "verify_name" {
			firstRedoID = shelved.id
		}
		save("搁置/"+tc.kind, shelved, created, reopenedStatus)
		older := shelved
		older.id, older.status, older.resolution = uuid.New(), "resolved", "undetermined"
		switch tc.kind {
		case "verify_artist_credit", "verify_artist_merge", "release_merge":
			older.target = newRelease(tc.kind + " 合成历史目标")
		case "local_cleanup":
			older.target = newRelease("合成本地辅助历史目标")
			older.members = []string{older.target, shelved.target}
		}
		save("同问题的旧历史/"+tc.kind, older, created.Add(-time.Minute), "")

		unsettled := newRow(tc.kind, "resolved", "undetermined")
		save("没定论/"+tc.kind, unsettled, created.Add(time.Minute), "waiting_model")
		kept := newRow(tc.kind, "resolved", "kept")
		save("保持不改/"+tc.kind, kept, created, "")
		older = kept
		older.id, older.resolution = uuid.New(), "undetermined"
		save("已有保持决定的旧历史/"+tc.kind, older, created.Add(-time.Minute), "")
		save("其他结论/"+tc.kind, newRow(tc.kind, "resolved", tc.otherResolution), created, "")
	}

	hidden := newRow("verify_name", "shelved", "")
	hidden.target = f.hidden
	save("不可见目标", hidden, at, "")
	hiddenCandidate := newRow("release_merge", "resolved", "undetermined")
	hiddenCandidate.candidate = f.hidden
	save("不可见并入候选", hiddenCandidate, at, "")
	oldRule := newRow("local_cleanup", "shelved", "")
	oldRule.ruleVersion--
	save("旧本地规则版本", oldRule, at, "")
	stale := newRow("verify_name", "resolved", "undetermined")
	save("旧名字摘要", stale, at, "")
	mustExec(t, app, `UPDATE curation_pending_items SET identity_digest='old-identity' WHERE id=$1`, stale.id)
	save("非判断类别", newRow("release_match", "shelved", ""), at, "")

	open := newRow("release_merge", "waiting_model", "")
	save("开放的并入项", open, at.Add(6*time.Hour), "")
	blocked := newRow("release_merge", "resolved", "undetermined")
	blocked.target = open.target
	save("同目标已有开放并入项", blocked, at, "")
	fresh := newRow("verify_name", "waiting_model", "")
	save("新名字核对项", fresh, at.Add(5*time.Hour), "")

	path := curationBase + "/judgements/redo"
	body := map[string]string{"mode": "unsettled"}
	key := uuid.New()
	requireAPIError(t, app.request(t, http.MethodPost, path, body, &f.ordinary, idempotencyHeader(key)), http.StatusForbidden, "forbidden")
	requireAPIError(t, app.request(t, http.MethodPost, path, body, &f.admin, map[string]string{
		"Origin": "https://other.test", "Idempotency-Key": key,
	}), http.StatusForbidden, "origin_forbidden")
	requireAPIError(t, app.request(t, http.MethodPost, path, body, &f.admin, nil), http.StatusBadRequest, "invalid_input")
	requireAPIError(t, app.request(t, http.MethodPost, path, body, &f.admin, idempotencyHeader("invalid-key")), http.StatusBadRequest, "invalid_input")
	requireAPIError(t, app.request(t, http.MethodPost, path, map[string]string{"mode": "unknown"}, &f.admin, idempotencyHeader(key)), http.StatusBadRequest, "invalid_input")
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_recheck_receipts`)

	requirePreview := func(want int) {
		t.Helper()
		got, err := f.writer.CountUnsettledJudgements(t.Context())
		requireCurationOK(t, err)
		if got != want {
			t.Fatalf("可重判数 %d，期望 %d", got, want)
		}
	}
	post := func(key string, count int) {
		t.Helper()
		response := app.request(t, http.MethodPost, path, body, &f.admin, idempotencyHeader(key))
		if response.Code != http.StatusOK {
			t.Fatalf("重判 HTTP %d，响应 %s", response.Code, response.Body)
		}
		requireExternalJSON(t, response.Body.Bytes(), map[string]int{"count": count, "reopened": count, "rejudged": 0})
	}
	const count = 10
	requirePreview(count)
	post(key, count)
	b3RequireCount(t, app, count, `SELECT count(*) FROM curation_pending_items WHERE evidence->'redo'->>'run'=$1`, key)
	for _, e := range expected {
		t.Run(e.label, func(t *testing.T) {
			row := e.row
			if e.reopenedStatus == "" {
				b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items
					WHERE id=$1 AND status=$2 AND resolution IS NOT DISTINCT FROM NULLIF($3,'') AND NOT evidence ? 'redo'`,
					row.id, row.status, row.resolution)
				return
			}
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items
				WHERE id=$1 AND status=$2 AND resolution IS NULL AND resolved_at IS NULL
				AND evidence->'redo' @> jsonb_build_object('run',$3::text,'prior_status',$4::text,'prior_resolution',NULLIF($5::text,''))`,
				row.id, e.reopenedStatus, key, row.status, row.resolution)
		})
	}
	requirePreview(0)

	later := newRow("verify_name", "resolved", "undetermined")
	later.insert(t, f, at.Add(8*time.Hour))
	requirePreview(1)
	post(key, count)
	requirePreview(1)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_recheck_receipts WHERE request_key=$1 AND scope='judge/unsettled' AND count=$2`, key, count)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution='undetermined' AND NOT evidence ? 'redo'`, later.id)

	for _, id := range []string{fresh.id, open.id, firstRedoID} {
		claimed, err := f.writer.ClaimModelKind(t.Context(), modelConversation(t, f), time.Now(), 1, []string{"release"}, "verify", "")
		requireCurationOK(t, err)
		if len(claimed) != 1 {
			t.Fatalf("领取 %d 条核对项，期望仅领取 %s", len(claimed), id)
		}
		if claimed[0].ID != id {
			t.Fatalf("领取 %s（%s），期望 %s", claimed[0].ID, claimed[0].Kind, id)
		}
	}
}
