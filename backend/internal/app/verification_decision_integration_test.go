package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func postVerificationDecision(t *testing.T, f *curationFixture, id, key, verdict, reason string) *httptest.ResponseRecorder {
	t.Helper()
	return f.application.request(t, http.MethodPost, curationBase+"/verifications/"+id+"/decision",
		curation.VerificationDecision{Verdict: verdict, Reason: reason}, &f.admin, idempotencyHeader(key))
}

func shelvedMergeVerification(t *testing.T, f *artistMergeFixture) string {
	t.Helper()
	return seedVerificationCandidate(t, f.application, f.a, "verify_artist_merge", "shelved", "", curation.VerificationCandidate{
		ReleaseID: f.a, ArtistA: f.primary, ArtistB: f.alias, Before: "Artist A", After: "Artist Alias", ExternalID: f.mbid,
	}, time.Now())
}

func TestPostgreSQLVerificationDecisionHTTP(t *testing.T) {
	for _, tc := range []struct {
		verdict, resolution string
	}{{"same", "same"}, {"different", "different"}, {"keep", "kept"}} {
		t.Run("署名/"+tc.verdict, func(t *testing.T) {
			f := newArtistProgram(t)
			item, artist, external := claimedArtistCredit(t, f)
			mustExec(t, f.application, `UPDATE curation_pending_items SET status='shelved',claimed_at=NULL WHERE id=$1`, item.ID)
			readCredits := func() string {
				t.Helper()
				return programString(t, f.application, `SELECT jsonb_agg(jsonb_build_array(c.track_id,c.role,c.position,c.artist_id,n.spelling) ORDER BY c.credit_id)::text
					FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id WHERE c.release_id=$1`, f.a)
			}
			creditsBefore := readCredits()
			operationType := "verification_decision"
			if tc.verdict == "same" {
				operationType = "external_link"
			}
			checkVerificationDecisionRoundTrip(t, f.curationFixture, item.ID, tc.verdict, tc.resolution, operationType, func(op string) {
				links := 0
				proposal := "open"
				if op != "" && tc.verdict == "same" {
					links, proposal = 1, "accepted"
					f.assertCount(t, 1, `SELECT count(*) FROM external_links WHERE source='musicbrainz' AND object_type='artist'
						AND object_id=$1 AND external_id=$2 AND operation_id=$3`, artist, external, op)
				}
				f.assertCount(t, links, `SELECT count(*) FROM external_links WHERE object_type='artist' AND object_id=$1`, artist)
				f.assertCount(t, 0, `SELECT count(*) FROM operations WHERE operation_type='artist_merge'`)
				f.assertCount(t, 1, `SELECT count(*) FROM curation_artist_credit_proposals WHERE id=$1 AND status=$2`, item.ID, proposal)
				if got := readCredits(); got != creditsBefore {
					t.Fatalf("署名改变：原为 %s，现为 %s", creditsBefore, got)
				}
			}, "artist a", "不同写法的合成乐团")
		})
		t.Run("合并/"+tc.verdict, func(t *testing.T) {
			f := newArtistMergeFixture(t)
			f.seedEvidence(t)
			item := shelvedMergeVerification(t, f)
			operationType := "verification_decision"
			if tc.verdict == "same" {
				operationType = "artist_merge"
			}
			checkVerificationDecisionRoundTrip(t, f.curationFixture, item, tc.verdict, tc.resolution, operationType, func(op string) {
				redirects := 0
				if op != "" && tc.verdict == "same" {
					redirects = 1
					f.assertCount(t, 1, `SELECT count(*) FROM artist_overrides WHERE artist_id=$1 AND redirect_artist_id=$2
						AND redirect_operation_id=$3`, f.alias, f.primary, op)
				}
				f.assertCount(t, redirects, `SELECT count(*) FROM artist_overrides WHERE artist_id IN ($1,$2) AND redirect_artist_id IS NOT NULL`, f.primary, f.alias)
			}, "artist a", "artist alias")
		})
	}
}

func checkVerificationDecisionRoundTrip(t *testing.T, f *curationFixture, item, verdict, resolution, operationType string,
	checkIdentity func(string), nameLow, nameHigh string) {
	t.Helper()
	const beforeReason = "先前依据不足"
	const reason = "人工核对合成身份资料"
	app := f.application
	mustExec(t, app, `UPDATE curation_pending_items SET shelved_reason='awaiting_evidence',
		evidence=evidence||jsonb_build_object('decision_reason',$2::text) WHERE id=$1`, item, beforeReason)
	readPending := func() string {
		t.Helper()
		return programString(t, app, `SELECT jsonb_build_object('status',status,'resolution',resolution,'resolved_at',resolved_at,
			'operation',decision_operation_id,'shelved_reason',shelved_reason,'evidence',evidence)::text
			FROM curation_pending_items WHERE id=$1`, item)
	}
	before := readPending()
	key := uuid.New()
	r := postVerificationDecision(t, f, item, key, verdict, "  "+reason+"  ")
	requireStewardAPIStatus(t, r, http.StatusOK)
	var got curation.VerificationDecisionResult
	requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &got))
	if !uuid.Valid(got.OperationID) || got.PendingItemID != item || got.Resolution != resolution {
		t.Fatalf("核对回执 %+v，期望项目 %s、结论 %s 与操作编号", got, item, resolution)
	}
	replay := postVerificationDecision(t, f, item, key, verdict, reason)
	requireStewardAPIStatus(t, replay, http.StatusOK)
	requireExternalJSON(t, replay.Body.Bytes(), got)
	requireAPIError(t, postVerificationDecision(t, f, item, key, verdict, reason+"（改动）"), 409, "idempotency_conflict")
	requireAPIError(t, postVerificationDecision(t, f, item, uuid.New(), verdict, reason), 409, "item_stale")

	b3RequireCount(t, app, 1, `SELECT count(*) FROM operations WHERE actor_id=$1 AND idempotency_key=$2 AND id=$3
		AND operation_type=$4 AND origin->>'decision_reason'=$5`, f.admin.id, key, got.OperationID, operationType, reason)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution=$2
		AND decision_operation_id=$3 AND evidence->>'decision_reason'=$4 AND resolved_at IS NOT NULL`, item, resolution, got.OperationID, reason)
	if verdict == "different" {
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_artist_negative_pairs WHERE name_low=$1 AND name_high=$2 AND reason=$3`, nameLow, nameHigh, reason)
	} else {
		b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_artist_negative_pairs`)
	}
	checkIdentity(got.OperationID)

	undo := f.undo(t, got.OperationID)
	if after := readPending(); after != before {
		t.Fatalf("撤销后核对项为 %s，期望恢复 %s", after, before)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_artist_negative_pairs`)
	checkIdentity("")
	if operationType == "verification_decision" {
		var page struct {
			Items []struct {
				ID, Type string
				Changes  json.RawMessage
				Reverts  *string
			}
		}
		getJSON(t, app, &f.admin, "/api/v1/operations", &page)
		wantRecords := map[string]string{got.OperationID: operationType, undo["operation_id"].(string): "revert"}
		for _, row := range page.Items {
			wantType, found := wantRecords[row.ID]
			if !found {
				continue
			}
			if row.Type != wantType || (wantType == "revert" && (row.Reverts == nil || *row.Reverts != got.OperationID)) {
				t.Fatalf("核对操作记录的类型或原操作不符：%+v", row)
			}
			requireExternalJSON(t, row.Changes, map[string]string{"kind": operationType, "verdict": verdict, "reason": reason})
			delete(wantRecords, row.ID)
		}
		if len(wantRecords) != 0 {
			t.Fatalf("操作列表缺少核对或撤销记录：%v", wantRecords)
		}
	}
}

func TestPostgreSQLVerificationDecisionHTTPValidation(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	at := time.Now()
	shelved := seedVerificationCandidate(t, app, f.a, "verify_artist_merge", "shelved", "", nil, at)
	waiting := seedVerificationCandidate(t, app, f.a, "verify_artist_merge", "waiting_model", "", nil, at)
	resolved := seedVerificationCandidate(t, app, f.a, "verify_artist_merge", "resolved", "different", nil, at)
	other := seedVerificationCandidate(t, app, f.a, "verify_name", "shelved", "", nil, at)
	legacy := seedVerificationCandidate(t, app, f.a, "verify_artist_credit", "resolved", "undetermined", map[string]string{"release_id": f.a}, at)
	for _, tc := range []struct {
		name, id, verdict, reason, code string
		status                          int
	}{
		{"无效结论", shelved, "undetermined", "理由", "invalid_input", 400},
		{"空理由", shelved, "different", " \n\t", "invalid_input", 400},
		{"找不到", uuid.New(), "keep", "理由", "not_found", 404},
		{"等待模型", waiting, "keep", "理由", "item_stale", 409},
		{"已确认为不同", resolved, "keep", "理由", "item_stale", 409},
		{"非艺人核对", other, "keep", "理由", "invalid_input", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireAPIError(t, postVerificationDecision(t, f, tc.id, uuid.New(), tc.verdict, tc.reason), tc.status, tc.code)
		})
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_verification_decisions`)
	t.Run("历史未定缺少提案时自动结案", func(t *testing.T) {
		r := postVerificationDecision(t, f, legacy, uuid.New(), "keep", "保留现状")
		requireStewardAPIStatus(t, r, http.StatusOK)
		requireExternalJSON(t, r.Body.Bytes(), map[string]string{"pending_item_id": legacy, "resolution": "stale"})
		b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_verification_decisions WHERE pending_item_id=$1`, legacy)
	})
	t.Run("历史未定可收尾并撤销", func(t *testing.T) {
		program := newArtistProgram(t)
		item, _, _ := claimedArtistCredit(t, program)
		mustExec(t, program.application, `UPDATE curation_pending_items SET status='resolved',resolution='undetermined',
			resolved_at=now(),claimed_at=NULL,conversation_id=NULL WHERE id=$1`, item.ID)
		checkVerificationDecisionRoundTrip(t, program.curationFixture, item.ID, "keep", "kept", "verification_decision", func(string) {}, "", "")
	})
}

func TestPostgreSQLStewardReviewVerificationDecision(t *testing.T) {
	const name = "api_decide_verification"
	if !catalogtools.SupportsReviewEvidence(name) {
		t.Fatal("身份核对工具缺少审查证据登记")
	}
	const reason = "合成模型认为现有记录不足以确认同一位"
	f := newArtistMergeFixture(t)
	item := shelvedMergeVerification(t, f)
	model := newStewardAPIFixtureWithReview(t, f.application, f.admin, "approved")
	conversation := model.conversation(t, "steward")
	response := model.ask(t, conversation, name, map[string]any{"pending_item_id": item, "verdict": "keep", "reason": reason})
	stewardAPIEvent(t, response, func(e runtime.Event) bool {
		return e.End != nil && e.End.Reason == runtime.EndCompleted
	})
	plan := stewardReviewPlan(t, model, conversation, name)
	if !plan.Items[0].Revertible {
		t.Fatal("管家中的身份核对项应可撤销")
	}
	payload, wire := stewardReviewRequest(t, model, plan.Items[0])
	var targets []struct {
		Type, ID, Source string
		Data             map[string]any
	}
	requireCurationOK(t, json.Unmarshal(payload.Evidence[0].Facts.Targets, &targets))
	if len(targets) != 1 || targets[0].Type != "release" || targets[0].ID != f.a ||
		targets[0].Source != "catalog_verification_evidence_untrusted" {
		t.Fatalf("独立审查没有从当前发行读取核对证据：%s", wire)
	}
	data := targets[0].Data
	if data["pending_item_id"] != item || data["before"] != "Artist A" || data["after"] != "Artist Alias" ||
		data["external_id"] != f.mbid || strings.Contains(string(wire), reason) {
		t.Fatalf("送审应包含双方的当前存储证据，并排除主模型的理由：%s", wire)
	}
	op := stewardReviewedOperation(t, model, conversation, plan)
	f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND resolution='kept' AND decision_operation_id=$2`, item, op)
}
