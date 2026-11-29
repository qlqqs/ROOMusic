package program

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLProgramModelRoute111RetiresIdentification(t *testing.T) {
	const previous int16 = 110
	f := newShelvedPendingFixture(t, "release_match")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	requirePendingRefreshOK(t, f.worker.ready(ctx))
	configured, err := curation.MatchModelConfigured(ctx, f.db)
	requirePendingRefreshOK(t, err)
	if !configured {
		t.Fatal("应先配置整理模型")
	}
	f.finder.completePage = true

	newTarget := func(title, kind string) (string, string) {
		t.Helper()
		id, track := f.release(t, title, "合成乐队")
		f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, id)
		f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
		if kind == "recording_match" {
			f.exec(t, `UPDATE releases SET candidate_kind='loose_unknown' WHERE id=$1`, id)
			f.exec(t, `UPDATE tracks SET source_status='missing' WHERE medium_id=(SELECT medium_id FROM tracks WHERE id=$1) AND id<>$1`, track)
		}
		return id, track
	}
	conversation, err := runtime.NewStore(f.db).CreateCurationConversation(ctx, f.adminID, "合成旧识别", "synthetic")
	requirePendingRefreshOK(t, err)
	var oldIDs []string
	for _, kind := range []string{"release_match", "recording_match"} {
		for _, status := range []string{"waiting_model", "in_progress", "shelved"} {
			id, _ := newTarget("合成旧识别 "+kind+" "+status, kind)
			item := uuid.New()
			oldIDs = append(oldIDs, item)
			f.exec(t, `INSERT INTO curation_pending_items
				(id,target_type,target_id,kind,status,rule_version,input_digest,evidence,conversation_id,claimed_at,
				 model_stop_code,shelved_reason,next_attempt_at)
				VALUES($1,'release',$2,$3,$4,$5,'synthetic','{}',
				 CASE WHEN $4='in_progress' THEN $6::uuid END,CASE WHEN $4='in_progress' THEN now() END,
				 CASE WHEN $4='shelved' THEN 'no_result' END,CASE WHEN $4='shelved' THEN '合成空答' END,
				 CASE WHEN $4='waiting_model' THEN now() END)`,
				item, id, kind, status, previous, conversation.ID)
		}
	}
	historical := f.releaseID
	f.exec(t, `UPDATE releases SET curation_confirmed=true WHERE id=$1`, historical)
	link, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{
		ReleaseID: historical, ExternalSource: "musicbrainz", Method: "model", Confidence: "certain", Key: uuid.New(),
		Source:        curation.Source{Kind: "model", Provider: "synthetic", Basis: "合成历史模型线索"},
		Links:         []curation.LinkIntent{{ObjectType: "release", ObjectID: historical, ExternalID: f.remote.ID, ExternalGroupID: f.remote.Group.ID}},
		CheckEvidence: func(context.Context, *sql.Tx) error { return nil },
	})
	requirePendingRefreshOK(t, err)
	now := f.worker.opts.Now()
	next := now.Add(90 * 24 * time.Hour)
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, historical, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "matched", CheckedAt: &now, FoundViaHint: true,
	}))
	rows, err := f.writer.LoadCurationEvidence(ctx, []string{historical})
	requirePendingRefreshOK(t, err)
	state := curation.WorkState{
		Subject: "release", TargetID: historical, Status: "matched", Generation: 7, RuleVersion: previous,
		MatchRuleVersion: previous, NextAttemptAt: &next,
		Result: jsonValue(map[string]any{"method": "model", "level": "release", "found_via_hint": true,
			"track_fields": "done", "artist_links": "done", "release_merge": "done"}),
	}
	releaseInputs(rows[historical]).record(&state)
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
	tx, err := f.db.BeginTx(ctx, nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	requirePendingRefreshOK(t, curation.QueueVerification(ctx, tx, "verify_name", IdentityDigest(rows[historical]),
		curation.VerificationCandidate{ReleaseID: historical, Field: "title", Before: "合成原标题", After: "合成原标题甲", Structure: true}))
	requirePendingRefreshOK(t, tx.Commit())

	var targets []string
	wantStatus := map[string]string{}
	for _, kind := range []string{"release_match", "recording_match"} {
		for _, status := range []string{"conflict", "unmatched"} {
			id, track := newTarget("合成新发行 "+kind+" "+status, kind)
			targets = append(targets, id)
			wantStatus[id] = status
			if status == "conflict" {
				tag := "mb_release"
				if kind == "recording_match" {
					tag = "mb_recording"
				}
				f.exec(t, `INSERT INTO track_identifiers(track_id,kind,value,ordinal) VALUES($1,$2,$3,1),($1,$2,$4,2)`, track, tag, uuid.New(), uuid.New())
			}
		}
	}
	requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))

	var closed int
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items
		WHERE id=ANY($1::uuid[]) AND status='resolved' AND resolution='superseded' AND resolved_at IS NOT NULL AND next_attempt_at IS NULL`, oldIDs).Scan(&closed))
	if closed != len(oldIDs) {
		t.Fatalf("应结清两类旧识别的三种状态，实际结清 %d/%d 项", closed, len(oldIDs))
	}
	claimed, err := f.writer.ClaimModelKind(ctx, conversation.ID, now, 10, []string{"release"}, "verify", historical)
	requirePendingRefreshOK(t, err)
	if len(claimed) != 1 || claimed[0].Kind != "verify_name" || claimed[0].Status != "in_progress" ||
		claimed[0].TargetID != historical || claimed[0].ConversationID != conversation.ID {
		t.Fatalf("收尾核对应仍能领取，实际 %+v", claimed)
	}
	var identification int
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items
		WHERE kind IN ('release_match','recording_match') AND NOT (id=ANY($1::uuid[]))`, oldIDs).Scan(&identification))
	if identification != 0 {
		t.Fatalf("程序生成了 %d 个新模型识别项", identification)
	}
	states, err := curation.LoadWorkStates(ctx, f.db, "release", targets)
	requirePendingRefreshOK(t, err)
	for _, id := range targets {
		if s := states[id]; s.Status != wantStatus[id] || s.MatchRuleVersion != MatchRuleVersion {
			t.Fatalf("新发行 %s 应得到规则 %d 的结论 %s，实际 %+v", id, MatchRuleVersion, wantStatus[id], s)
		}
	}
	var owner, method string
	var foundViaHint bool
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT l.operation_id,l.method,m.found_via_hint
		FROM external_links l JOIN curation_release_match_results m ON m.match_operation_id=l.operation_id
		WHERE l.object_type='release' AND l.object_id=$1 AND l.external_id=$2 AND m.status='matched'`, historical, f.remote.ID).Scan(&owner, &method, &foundViaHint))
	if owner != link.OperationID || method != "model" || !foundViaHint {
		t.Fatalf("应保留原模型对应和线索标记，实际 %s/%s/%t", owner, method, foundViaHint)
	}
}
