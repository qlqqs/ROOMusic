package program

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func versionClueEvidence(t *testing.T, f pendingRefreshFixture, id string) catalog.CurationEvidence {
	t.Helper()
	rows, err := f.writer.LoadCurationEvidence(t.Context(), []string{id})
	requirePendingRefreshOK(t, err)
	e, ok := rows[id]
	if !ok {
		t.Fatalf("缺少发行 %s 的识别依据", id)
	}
	return e
}

func projectVersionClueScopes(t *testing.T, f pendingRefreshFixture, ids ...string) {
	t.Helper()
	ctx := t.Context()
	tx, err := f.db.BeginTx(ctx, nil)
	requirePendingRefreshOK(t, err)
	defer tx.Rollback()
	requirePendingRefreshOK(t, curation.ProjectCorrectionScopes(ctx, tx, ids, nil))
	requirePendingRefreshOK(t, tx.Commit())
}

type versionClueCitation struct{ field, value, quote string }

func completeVersionClueCorrection(t *testing.T, f pendingRefreshFixture, id string, citations ...versionClueCitation) {
	t.Helper()
	ctx := t.Context()
	comments := make([]map[string]string, 0, len(citations))
	for _, c := range citations {
		comments = append(comments, map[string]string{"key": "COMMENT", "value": c.quote})
	}
	f.exec(t, `UPDATE tracks SET scan_tags=jsonb_build_object('comments',$2::jsonb)
		WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id, jsonValue(comments))
	projectVersionClueScopes(t, f, id)
	others, err := queueIDs(f.db.QueryContext(ctx, `SELECT 'release/'||id FROM releases WHERE id<>$1`, id))
	requirePendingRefreshOK(t, err)
	claims, err := f.writer.ReadyCorrections(ctx, time.Now(), others)
	requirePendingRefreshOK(t, err)
	if len(claims) != 1 || !slices.Contains(claims[0].Releases, id) {
		t.Fatalf("应领取合成发行所属的修正范围：%+v", claims)
	}
	run := uuid.New()
	items, err := f.writer.ClaimCorrections(ctx, run, claims)
	requirePendingRefreshOK(t, err)
	if len(items) != 1 {
		t.Fatalf("应领取一个修正范围：%+v", items)
	}
	fields := make([]curation.FillField, 0, len(citations))
	for _, release := range items[0].Releases {
		if release.ID == id {
			for _, c := range citations {
				fields = append(fields, curation.FillField{Target: id, Field: c.field, Value: c.value,
					Source: curation.FillCitation{File: release.Files[0].ID, Tag: "COMMENT", Quote: c.quote}})
			}
		}
	}
	checks := curation.CheckFillFields(items[0], fields)
	if len(checks) != len(citations) || slices.ContainsFunc(checks, func(c curation.FillCheck) bool { return !c.Accepted || !c.Different }) {
		t.Fatalf("版本线索应通过本地出处核对：%+v", checks)
	}
	batch, err := f.writer.OpenBatch(ctx, "model")
	requirePendingRefreshOK(t, err)
	requirePendingRefreshOK(t, f.writer.CompleteCorrection(ctx, run, batch.ID, f.adminID, "synthetic", items[0], checks))
}

func TestPostgreSQLProgramRule116EditionClueAuthority(t *testing.T) {
	f := newPendingRefreshFixture(t)
	ctx := t.Context()
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	id, _ := f.release(t, "合成唱片", "合成乐队")
	base, original := b3Album(5)
	original.ID, original.Disambiguation = "standard", "Standard Edition"
	deluxe := original
	deluxe.ID, deluxe.Disambiguation = "deluxe", "Deluxe Edition"
	assertEdition := func(id, want string, corrected bool, wantID string) catalog.CurationEvidence {
		t.Helper()
		e := versionClueEvidence(t, f, id)
		if e.LocalVersionClues().Edition != want || e.Corrected["edition"] != corrected {
			t.Fatalf("选版说明 %q，人工修正 %v，期望 %q/%v", e.LocalVersionClues().Edition, e.Corrected["edition"], want, corrected)
		}
		base.Edition, base.ModelVersionClues, base.Corrected = e.Edition, e.ModelVersionClues, e.Corrected
		result := DecideAlbum(base, "search", []sources.Release{original, deluxe})
		if wantID == "" {
			wantSoftAlbumMatch(t, result, "release_group", original.Group.ID)
		} else {
			wantSoftAlbumMatch(t, result, "release", wantID)
		}
		return e
	}
	before := assertEdition(id, "", false, "")
	completeVersionClueCorrection(t, f, id, versionClueCitation{"edition", "Deluxe Edition", "合成唱片 (Deluxe Edition)"})
	model := assertEdition(id, "Deluxe Edition", false, deluxe.ID)
	if model.ModelVersionClues.Edition != "Deluxe Edition" || IdentityDigest(model) == IdentityDigest(before) {
		t.Fatalf("模型修正应成为识别依据：%+v", model.ModelVersionClues)
	}
	for _, tc := range []struct {
		mode, text, want, wantID string
		corrected                bool
	}{
		{catalog.CorrectionSet, "Standard Edition", "Standard Edition", original.ID, true},
		{catalog.CorrectionNull, "", "", "", true},
		{catalog.CorrectionClear, "", "Deluxe Edition", deluxe.ID, false},
	} {
		current, err := governance.NewStore(f.db).LoadCorrectionState(ctx, id)
		requirePendingRefreshOK(t, err)
		request := governance.CorrectionRequest{ReleaseID: id, ExpectedRevision: current.Revision,
			Changes: map[string]governance.CorrectionChange{"edition": {Mode: tc.mode, Text: tc.text}}}
		_, err = operations.Run(ctx, f.db, operations.Spec{ActorID: f.adminID, Type: operations.TypeReleaseCorrection, Key: uuid.New(),
			Fingerprint: request.Fingerprint()}, governance.CorrectionExecutor(request))
		requirePendingRefreshOK(t, err)
		assertEdition(id, tc.want, tc.corrected, tc.wantID)
	}
	externalID, _ := f.release(t, "外部版本说明样本", "合成乐队")
	externalBefore := assertEdition(externalID, "", false, "")
	_, err = f.writer.Apply(ctx, curation.Request{ReleaseID: externalID, Key: uuid.New(),
		Source: curation.Source{Kind: "source", Provider: "musicbrainz"},
		Fields: map[string]catalog.CorrectionIntent{"edition": {Mode: catalog.CorrectionSet, Value: "Standard Edition"}},
	})
	requirePendingRefreshOK(t, err)
	external := assertEdition(externalID, "", false, "")
	if external.Automatic["edition"] || external.ModelVersionClues.Edition != "" || IdentityDigest(external) != IdentityDigest(externalBefore) {
		t.Fatalf("外部版本说明不应改变本地识别摘要：自动字段 %v，模型线索 %+v", external.Automatic, external.ModelVersionClues)
	}
}

func TestPostgreSQLProgramRule116CorrectionClueRemovalQueuesRelease(t *testing.T) {
	for _, name := range []string{"撤销修正", "范围源摘要失效"} {
		t.Run(name, func(t *testing.T) {
			f := newPendingRefreshFixture(t)
			ctx := t.Context()
			requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
			_, err := f.writer.SetSettings(ctx, f.adminID, true)
			requirePendingRefreshOK(t, err)
			id, first := f.release(t, "合成唱片", "合成乐队")
			before := versionClueEvidence(t, f, id)
			completeVersionClueCorrection(t, f, id,
				versionClueCitation{"medium", "Vinyl", "合成唱片 [Vinyl]"},
				versionClueCitation{"region", "日本", "合成唱片 (日本)"},
			)
			active := versionClueEvidence(t, f, id)
			if active.ModelVersionClues != (catalog.VersionClues{Medium: "vinyl", Region: "日本"}) || IdentityDigest(active) == IdentityDigest(before) {
				t.Fatalf("有效的介质和地区应改变识别摘要：%+v", active.ModelVersionClues)
			}
			state := curation.WorkState{Subject: "release", TargetID: id, Status: "unmatched", Generation: 7, PatrolRevision: 4,
				RuleVersion: MatchRuleVersion, MatchRuleVersion: MatchRuleVersion}
			releaseInputs(active).record(&state)
			requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
			f.exec(t, `UPDATE curation_work_states SET needs_work=false,patrol_revision=$2 WHERE subject='release' AND target_id=$1`, id, state.PatrolRevision)
			if name == "撤销修正" {
				reverter := curation.NewReverter(f.db, curation.CorrectionOperations{Writer: f.writer})
				result, err := reverter.RevertCorrections(ctx, f.adminID, uuid.New(), id, "", "synthetic")
				requirePendingRefreshOK(t, err)
				if result.Reverted != 1 || len(result.Skipped) != 0 {
					t.Fatalf("应撤销唯一的模型修正操作：%+v", result)
				}
			} else {
				f.exec(t, `UPDATE tracks SET scan_tags='{}' WHERE id=$1`, first)
				projectVersionClueScopes(t, f, id)
			}
			after := versionClueEvidence(t, f, id)
			if after.ModelVersionClues != (catalog.VersionClues{}) || IdentityDigest(after) != IdentityDigest(before) || after.FileDigest != active.FileDigest {
				t.Fatalf("移除两项线索后应恢复删除前的无修正摘要，线索 %+v，识别摘要 %s → %s，文件摘要 %s → %s",
					after.ModelVersionClues, IdentityDigest(before), IdentityDigest(after), active.FileDigest, after.FileDigest)
			}
			var queued bool
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT status='pending' AND needs_work AND patrol_revision=$2
				FROM curation_work_states WHERE subject='release' AND target_id=$1`, id, state.PatrolRevision+1).Scan(&queued))
			if !queued {
				t.Fatal("有效版本线索失效后应重新排队")
			}
		})
	}
}

func TestPostgreSQLProgramRule116CorrectionClueReviewsExistingMatch(t *testing.T) {
	for _, tc := range []struct {
		name                                    string
		releaseLevel, ambiguous, differentGroup bool
	}{
		{name: "组级选出同组确切版"},
		{name: "同组仍有多版", ambiguous: true},
		{name: "组级不切换到其他组", differentGroup: true},
		{name: "版本存疑仍保留已有版", releaseLevel: true, ambiguous: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditionReviewFixture(t, editionReviewCase{correction: true, releaseLevel: tc.releaseLevel, leaveUnprojected: true})
			ctx := t.Context()
			f.exec(t, `UPDATE curation_work_states SET next_attempt_at=now()+interval '1 day',
				result=result || '{"artist_links":"done","release_merge":"done"}'::jsonb
				WHERE subject='release' AND target_id=$1`, f.releaseID)
			f.edition.Disambiguation = "Deluxe Edition"
			f.saveSnapshot(t)
			other := f.edition
			other.ID, other.Disambiguation = uuid.New(), "Standard Edition"
			if tc.ambiguous {
				other.Disambiguation = f.edition.Disambiguation
			}
			if tc.differentGroup {
				f.edition.Group.ID = uuid.New()
				other.Group.ID = f.edition.Group.ID
			}
			f.query.byName = func(q curation.ReleaseSearch) curation.ReleasePage {
				if q.Title != f.edition.Title {
					t.Fatalf("应按合成发行标题复核：%+v", q)
				}
				return editionPage(other, f.edition)
			}
			requirePendingRefreshOK(t, f.worker.refreshReleaseQueue(ctx, f.releaseID))
			before := testQueueWorkState(t, f.worker, "release", f.releaseID)
			_, ready, err := f.worker.nextQueueItem(ctx, "release")
			requirePendingRefreshOK(t, err)
			if ready {
				t.Fatal("线索到达前不应领取换版")
			}
			completeVersionClueCorrection(t, f.pendingRefreshFixture, f.releaseID,
				versionClueCitation{"edition", "Deluxe Edition", "合成唱片 (Deluxe Edition)"})
			after := testQueueWorkState(t, f.worker, "release", f.releaseID)
			if after.Status != "matched" || after.NextAttemptAt == nil || before.NextAttemptAt == nil || !after.NextAttemptAt.Before(*before.NextAttemptAt) ||
				after.PatrolRevision != before.PatrolRevision+1 || IdentityDigest(f.evidence(t)) == before.IdentityDigest {
				t.Fatalf("模型选版线索变化应立即唤醒复核：原状态 %+v，当前 %+v", before, after)
			}
			f.now = after.NextAttemptAt.Add(time.Second)
			requirePendingRefreshOK(t, f.worker.refreshReleaseQueue(ctx, f.releaseID))
			if err := f.worker.processQueueItem(ctx, f.queue(t)); !errors.Is(err, errReleaseChanged) {
				t.Fatalf("应按新版线索完成复核：%v", err)
			}
			if want := []string{"name:" + f.edition.Title}; !slices.Equal(f.query.lookups, want) {
				t.Fatalf("本地无确切编号时应按标题认版：%v，期望 %v", f.query.lookups, want)
			}
			if !tc.ambiguous && !tc.differentGroup {
				got := f.evidence(t)
				if got.ExternalID != f.edition.ID || got.ReleaseGroupMatchID != "" || got.ExternalGroupID != f.edition.Group.ID {
					t.Fatalf("应切换到原组的具体版本：发行 %s，组级对应 %s，发行组 %s", got.ExternalID, got.ReleaseGroupMatchID, got.ExternalGroupID)
				}
				f.count(t, 1, `SELECT count(*) FROM operations WHERE id=$1 AND origin->>'basis'='本地版本线索变化后认到确切版本'`, got.MatchOperationID)
				f.count(t, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, f.oldOwner)
				return
			}
			f.count(t, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND operation_id=$2 AND checked_at=$3`, f.releaseID, f.oldOwner, f.now)
			f.count(t, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id IN ($1,$2)`, f.oldOwner, f.oldFields)
			f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='release' AND target_id=$1
				AND status='matched' AND generation=7 AND NOT needs_work AND NOT result ? 'version_clues_changed' AND next_attempt_at=$2`, f.releaseID, f.now.Add(editionReviewInterval))
		})
	}
}
