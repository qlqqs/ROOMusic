package app

import (
	"encoding/json"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestPostgreSQLNameTypoWithTitleFeaturedArtist(t *testing.T) {
	const original, external, patched = "Nörth―Lumem!", "Nörth-Lumen", "Nörth―Lumen!"
	const suffix, title = " feat. Cirra", "Signal (feat. Cirra)"
	const before, after = original + suffix, patched + suffix
	storedBefore := metadata.CanonicalTrackArtist(before)
	f := newProgramFixture(t)
	app := f.application
	track, remote := f.tagged(t)
	recording := &remote.Media[0].Tracks[0]
	recording.Title, recording.Artists = title, []sources.Credit{{Name: external}}
	f.source.releases[remote.ID] = remote
	mustExec(t, app, `UPDATE tracks SET title=$2, artist=$3,
		scan_tags=jsonb_build_object('title_featured_artist',$4::text) WHERE id=$1`,
		track, title, storedBefore, before)
	scan := uuid.New()
	mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, scan)
	mustExec(t, app, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
		VALUES($1,$2,'artist','tag',false,$3)`, track, scan, original)
	refreshFixtureLayers(t, app, f.a)
	publishSearch(t, app)
	store := catalog.NewStore(app.database)
	checkDisplay := func(phase, want string) {
		t.Helper()
		detail, err := store.LoadTrackDetail(t.Context(), track)
		requireCurationOK(t, err)
		if detail.Artist != want {
			t.Errorf("%s的显示署名 = %q，期望 %q", phase, detail.Artist, want)
		}
	}
	checkDisplay("核对前", before)

	f.enable(t)
	f.run(t)
	id := programString(t, app, `SELECT id FROM curation_pending_items
		WHERE target_id=$1 AND kind='verify_name' AND evidence->>'field'='artist' AND evidence->>'track_id'=$2`, f.a, track)
	ctx := t.Context()
	pending, err := f.writer.PendingItem(ctx, id)
	requireCurationOK(t, err)
	var queued curation.VerificationCandidate
	requireCurationOK(t, json.Unmarshal(pending.Evidence, &queued))
	if queued.Before != storedBefore || queued.After != after || queued.ExternalValue != external || queued.TitleFeaturedSuffix != suffix {
		t.Errorf("入队证据 = %+v，期望改前 %q、改后 %q、外部署名 %q 和嘉宾后缀 %q", queued, storedBefore, after, external, suffix)
	}

	item := modelClaim(t, f.curationFixture, modelConversation(t, f.curationFixture), pending)
	matcher := program.NewModelMatcher(app.database, f.writer, f.gate)
	plan, err := matcher.VerificationPlan(ctx, item, curation.VerificationInput{ItemID: id, Verdict: "typo", Reason: "外部署名证实主艺人有一字拼写差异"})
	requireCurationOK(t, err)
	if plan.Method != "external_value" || plan.Candidate != queued {
		t.Errorf("外部重取证的方式 = %q，候选 = %+v，期望外部署名佐证且候选与入队一致", plan.Method, plan.Candidate)
	}
	op, err := f.writer.ApplyVerification(ctx, item, plan, f.batch(t, "model"), uuid.New(), "synthetic")
	requireCurationOK(t, err)
	requireTrackAutoOwner(t, f.curationFixture, track, "artist", after, op)
	checkDisplay("写入后", after)

	f.undo(t, op)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_owned_field_values
		WHERE track_id=$1 AND field='artist' AND operation_id=$2`, track, op)
	checkDisplay("撤销后", before)
}

func TestPostgreSQLNameTypoReverify(t *testing.T) {
	const original, external, patched = "巌蛇羅―ガンダラ―", "巌陀羅 —ガンダラ—", "巌陀羅―ガンダラ―"
	for _, name := range []string{"active_model_value", "manual_override", "changed_model_value"} {
		t.Run(name, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			app := f.application
			track, _ := externalTrack(t, app, f.a)
			mustExec(t, app, `UPDATE tracks SET title=$2 WHERE id=$1`, track, original)
			refreshFixtureLayers(t, app, f.a)

			req := trackAutoRequest(track, f.a, "test-model", "", map[string]any{"title": external})
			req.Source = curation.Source{Kind: "model", Provider: "test-model", Basis: "external_value", WriterLevel: catalog.LevelModelReference}
			oldOwner := applyTrackAuto(t, f, req)
			evidence, err := json.Marshal(curation.VerificationCandidate{
				ReleaseID: f.a, TrackID: track, Field: "title", Before: original, After: external, ExternalValue: external, Structure: true,
			})
			requireCurationOK(t, err)
			item := uuid.New()
			mustExec(t, app, `INSERT INTO curation_pending_items
				(id,target_type,target_id,kind,status,rule_version,input_digest,evidence,resolution,resolved_at,decision_operation_id)
				VALUES($1,'release',$2,'verify_name','resolved',2,'synthetic',$3,'model_verified',now(),$4)`, item, f.a, evidence, oldOwner)

			wantTitle, wantModelTitle, wantOwner := patched, patched, ""
			switch name {
			case "manual_override":
				wantTitle, wantModelTitle, wantOwner = "人工修订标题", external, oldOwner
				revision := countRows(t, app, `SELECT edit_revision FROM track_effective WHERE id=$1`, track)
				correctTrackForCuration(t, f, track, revision, map[string]any{"title": setChange(wantTitle)})
			case "changed_model_value":
				wantTitle = "后来模型修订标题"
				req.Key, req.Fields["title"] = uuid.New(), autoIntent(wantTitle)
				wantModelTitle, wantOwner = wantTitle, applyTrackAuto(t, f, req)
			}
			expectedOperations := countRows(t, app, `SELECT count(*) FROM operations WHERE operation_type='track_auto_correction'`)
			requireCurationOK(t, f.writer.ReverifyNameTypos(t.Context()))
			var version int
			var rewrite string
			requireCurationOK(t, app.database.QueryRowContext(t.Context(), `SELECT rule_version,
				COALESCE(evidence->>'typo_rewrite_operation_id','') FROM curation_pending_items WHERE id=$1`, item).Scan(&version, &rewrite))
			if version != 3 || (name == "active_model_value" && !uuid.Valid(rewrite)) || (name != "active_model_value" && rewrite != "") {
				t.Fatalf("历史项核对结果为版本 %d、改写操作 %q", version, rewrite)
			}
			if name == "active_model_value" {
				expectedOperations++
				wantOwner = rewrite
				b3RequireCount(t, app, 1, `SELECT count(*) FROM operations WHERE id=$1 AND operation_type='track_auto_correction'
					AND origin->>'provider_kind'='model' AND origin->>'provider'='test-model' AND origin->>'basis'='external_value'`, rewrite)
			}
			requireTrackAutoOwner(t, f, track, "title", wantModelTitle, wantOwner)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title=$2`, track, wantTitle)

			requireCurationOK(t, f.writer.ReverifyNameTypos(t.Context()))
			b3RequireCount(t, app, expectedOperations, `SELECT count(*) FROM operations WHERE operation_type='track_auto_correction'`)
			if rewrite != "" {
				f.undo(t, rewrite)
				requireTrackAutoOwner(t, f, track, "title", external, oldOwner)
				requireCurationOK(t, f.writer.ReverifyNameTypos(t.Context()))
				b3RequireCount(t, app, expectedOperations, `SELECT count(*) FROM operations WHERE operation_type='track_auto_correction'`)
				b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title=$2`, track, external)
			}
		})
	}
}

func TestPostgreSQLNameTypoExceptionAcceptDecline(t *testing.T) {
	const original, external, patched = "The  Xast—Letter!", "THE EAST — LETTER?", "The East—Letter!"
	for _, action := range []string{"accept", "decline"} {
		t.Run(action, func(t *testing.T) {
			f := newSchedulerFixture(t)
			track, _ := externalTrack(t, f.application, f.a)
			mustExec(t, f.application, `UPDATE tracks SET title=$2 WHERE id=$1`, track, original)
			refreshFixtureLayers(t, f.application, f.a)
			id := queueModelVerification(t, f, "verify_name", curation.VerificationCandidate{
				ReleaseID: f.a, TrackID: track, Field: "title", Before: original, After: external, ExternalValue: external, Structure: true,
			})
			conversation := modelConversation(t, f.curationFixture)
			item := modelClaim(t, f.curationFixture, conversation, f.item(t, id))
			input, err := json.Marshal(curation.VerificationInput{ItemID: item.ID, Verdict: "typo", Reason: "合成模型判定"})
			requireCurationOK(t, err)
			preview, err := json.Marshal(map[string]any{"changes": []curation.MatchChange{{Field: "title", Before: original, After: patched}}})
			requireCurationOK(t, err)
			exception, err := f.writer.RecordSuggestion(t.Context(), curation.ModelException{
				PendingItemID: item.ID, ConversationID: &conversation, Provider: "test-model", Tool: "submit_verification",
				Input: input, Preview: preview,
				Review: curation.ExceptionReview{ID: uuid.New(), Model: "test-review", Source: "model", Decision: "rejected", Reasons: []string{"合成拒绝理由"}},
			})
			requireCurationOK(t, err)

			resolver := model.NewExceptionResolver(f.application.database, f.writer, nil)
			if action == "accept" {
				decision, err := resolver.Accept(t.Context(), exception, f.admin.id, "synthetic")
				requireCurationOK(t, err)
				if decision.Status != "accepted" || len(decision.OperationIDs) != 1 {
					t.Fatalf("采纳结果 = %+v", decision)
				}
				var stored, effective string
				requireCurationOK(t, f.application.database.QueryRowContext(t.Context(), `
					SELECT c.value #>> '{}',t.title FROM track_corrections c JOIN track_effective t ON t.id=c.track_id
					WHERE c.track_id=$1 AND c.field='title'`, track).Scan(&stored, &effective))
				if stored != patched || effective != patched {
					t.Fatalf("采纳后存储值 = %q，显示值 = %q，期望两者都为 %q", stored, effective, patched)
				}
			} else {
				decision, err := resolver.Decline(t.Context(), exception, f.admin.id)
				requireCurationOK(t, err)
				if decision.Status != "declined" {
					t.Fatalf("拒绝结果 = %+v", decision)
				}
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_suppressions WHERE target_type='track'
					AND target_id=$1 AND subject='title' AND value->>'value'=$2`, track, patched)
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title=$2`, track, original)
			}
		})
	}
}
