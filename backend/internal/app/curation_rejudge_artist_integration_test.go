package app

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLRejudgePreservesManualDecisions(t *testing.T) {
	for _, tc := range []struct{ verdict, resolution string }{{"keep", "kept"}, {"different", "different"}} {
		t.Run(tc.verdict, func(t *testing.T) {
			f := newArtistMergeFixture(t)
			f.enable(t)
			f.seedEvidence(t)
			id := shelvedMergeVerification(t, f)
			r := postVerificationDecision(t, f.curationFixture, id, uuid.New(), tc.verdict, "人工核对合成身份")
			requireStewardAPIStatus(t, r, http.StatusOK)
			op := decodeJSONMap(t, r)["operation_id"].(string)
			postRejudge(t, f.curationFixture, uuid.New(), 0, 0)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items
				WHERE id=$1 AND status='resolved' AND resolution=$2 AND decision_operation_id=$3
				AND NOT evidence ? 'rejudge'`, id, tc.resolution, op)
		})
	}
}

func TestPostgreSQLRejudgeSamePreservesManualNegativePair(t *testing.T) {
	f := newArtistProgram(t)
	item, artist, external := claimedArtistCredit(t, f)
	requireCurationOK(t, f.writer.FinishIdentityNegative(t.Context(), item, "原始模型判断", "synthetic"))
	postRejudge(t, f.curationFixture, uuid.New(), 1, 0)
	current := modelClaim(t, f.curationFixture, modelConversation(t, f.curationFixture), item)
	if !current.RejudgingDifferent() {
		t.Fatal("重开的模型否定结论缺少 rejudge 标记")
	}
	// 模型领取之后，人工为同一名字对补写明确的否定结论。
	mustExec(t, f.application, `UPDATE curation_artist_negative_pairs n SET model='manual',reason='人工核对'
		FROM curation_pending_items p WHERE p.id=$1 AND n.name_low=p.evidence->>'pair_low' AND n.name_high=p.evidence->>'pair_high'`, item.ID)
	op := applySameArtist(t, f.curationFixture, current)
	f.assertCount(t, 1, `SELECT count(*) FROM curation_artist_negative_pairs n JOIN curation_pending_items p
		ON n.name_low=p.evidence->>'pair_low' AND n.name_high=p.evidence->>'pair_high'
		WHERE p.id=$1 AND n.model='manual' AND n.reason='人工核对'`, item.ID)
	f.assertCount(t, 1, `SELECT count(*) FROM external_links WHERE object_id=$1 AND external_id=$2 AND operation_id=$3`, artist, external, op)
}

func requireRejudgePair(t *testing.T, f *curationFixture, item, reason string) {
	t.Helper()
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items p JOIN curation_artist_negative_pairs n
	ON n.name_low=p.evidence->>'pair_low' AND n.name_high=p.evidence->>'pair_high'
	WHERE p.id=$1 AND p.status='resolved' AND p.resolution='different' AND p.decision_operation_id IS NULL AND n.reason=$2`, item, reason)
}

func testRejudgeCredit(t *testing.T) {
	for _, human := range []bool{false, true} {
		name, outcome := "仍是模型对应", "rejudge_replaced"
		if human {
			name, outcome = "已换成人工对应", "rejudge_replaced_forced"
		}
		t.Run(name, func(t *testing.T) {
			f := newArtistProgram(t)
			item, artist, _ := claimedArtistCredit(t, f)
			op := applySameArtist(t, f.curationFixture, item)
			var removed []operations.RemovedLink
			if human {
				mustExec(t, f.application, `DELETE FROM external_links WHERE operation_id=$1`, op)
				external := uuid.New()
				req := artistLinkRequest(f.a, artist, external)
				req.ConfirmedBy = f.admin.id
				newer := curationCApplyLinks(t, f.curationFixture, req)
				row := programString(t, f.application, `SELECT id FROM external_links WHERE operation_id=$1`, newer.OperationID)
				removed = []operations.RemovedLink{{ID: row, Source: "musicbrainz", ObjectType: "artist", ObjectID: artist, ExternalID: external, OperationID: newer.OperationID}}
			}
			shadow := submitShadow(t, f.curationFixture, op, "different", outcome)
			requireRejudgePair(t, f.curationFixture, item.ID, "重查合成证据")
			f.assertCount(t, 0, `SELECT count(*) FROM external_links WHERE object_type='artist' AND object_id=$1 AND source='musicbrainz'`, artist)
			f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items p JOIN operations r ON r.id=(p.evidence->>'revert_operation_id')::uuid
			WHERE p.id=$1 AND p.evidence->>'outcome'=$2 AND r.reverts_operation_id=$3`, shadow, outcome, op)
			raw := programString(t, f.application, `SELECT coalesce(evidence->'removed_links','null') FROM curation_pending_items WHERE id=$1`, shadow)
			requireExternalJSON(t, json.RawMessage(raw), removed)
		})
	}
}

func testRejudgeArtistMerge(t *testing.T) {
	f := newArtistMergeFixture(t)
	op := applyJudgedArtistMerge(t, f)
	item := programString(t, f.application, `SELECT id FROM curation_pending_items WHERE decision_operation_id=$1`, op)
	const name = "存活艺人后来的艺名"
	response := f.application.request(t, "PATCH", "/api/v1/artists/"+f.primary+"/name", map[string]any{"expected_revision": f.revision(t, f.primary), "mode": "set", "name": name}, &f.admin, idempotencyHeader(uuid.New()))
	if response.Code != 200 {
		t.Fatalf("改名 HTTP %d：%s", response.Code, response.Body)
	}
	rename := decodeJSONMap(t, response)["operation_id"].(string)
	submitShadow(t, f.curationFixture, op, "different", "rejudge_replaced_forced")
	requireRejudgePair(t, f.curationFixture, item, "重查合成证据")
	f.assertCount(t, 0, `SELECT count(*) FROM artist_overrides WHERE artist_id=$1 AND redirect_artist_id IS NOT NULL`, f.alias)
	f.assertCount(t, 1, `SELECT count(*) FROM artist_overrides WHERE artist_id=$1 AND display_name=$2 AND name_operation_id=$3`, f.primary, name, rename)
}

func testRejudgeDifferent(t *testing.T) {
	f := newArtistProgram(t)
	item, artist, external := claimedArtistCredit(t, f)
	const reason = "原始身份判断"
	requireCurationOK(t, f.writer.FinishIdentityNegative(t.Context(), item, reason, "synthetic"))
	requireRejudgePair(t, f.curationFixture, item.ID, reason)
	original := programString(t, f.application, `SELECT xmin::text FROM curation_artist_negative_pairs`)
	before := countRows(t, f.application, `SELECT count(*) FROM operations`)
	for _, same := range []bool{false, true} {
		postRejudge(t, f.curationFixture, uuid.New(), 1, 0)
		current := modelClaim(t, f.curationFixture, modelConversation(t, f.curationFixture), item)
		if !current.RejudgingDifferent() {
			t.Fatal("原地项缺少 rejudge 标记")
		}
		if !same {
			requireCurationOK(t, f.writer.FinishIdentityNegative(t.Context(), current, "第二次核对", "test-main"))
			requireRejudgePair(t, f.curationFixture, item.ID, reason)
			f.assertCount(t, 1, `SELECT count(*) FROM curation_artist_negative_pairs WHERE xmin::text=$1`, original)
			f.assertCount(t, before, `SELECT count(*) FROM operations`)
			continue
		}
		// 记录删除否定对的事务，与新操作的插入事务直接对照。
		mustExec(t, f.application, `CREATE TABLE rejudge_pair_deletions(name_low text, name_high text)`)
		mustExec(t, f.application, `CREATE FUNCTION audit_pair_delete() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN INSERT INTO rejudge_pair_deletions VALUES (OLD.name_low,OLD.name_high); RETURN OLD; END $$`)
		mustExec(t, f.application, `CREATE TRIGGER audit_pair_delete AFTER DELETE ON curation_artist_negative_pairs FOR EACH ROW EXECUTE FUNCTION audit_pair_delete()`)
		op := applySameArtist(t, f.curationFixture, current)
		f.assertCount(t, 1, `SELECT count(*) FROM rejudge_pair_deletions d JOIN operations o ON o.xmin=d.xmin WHERE o.id=$1`, op)
		f.assertCount(t, 0, `SELECT count(*) FROM curation_artist_negative_pairs`)
		f.assertCount(t, 1, `SELECT count(*) FROM external_links WHERE object_id=$1 AND external_id=$2 AND operation_id=$3`, artist, external, op)
		f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution='model_verified' AND decision_operation_id=$2 AND NOT evidence ? 'rejudge'`, item.ID, op)
	}
}
