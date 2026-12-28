package app

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func testForcedArtistMerge(t *testing.T) {
	t.Run("保留存活艺人的改名和新对应", func(t *testing.T) {
		f := newArtistMergeFixture(t)
		sample := artistSamples{t: t, app: f.application}
		key := sample.key(f.alias)
		// 记录原有的逐轨覆盖，撤销后还要核对它的写入者。
		prior, _ := f.correct(t, f.a, 1, map[string]any{"label": setChange("合成厂牌")})
		mustExec(t, f.application, `INSERT INTO artist_assignment_overrides(track_id,key_id,artist_id,operation_id) VALUES($1,$2,$3,$4)`, f.track, key, f.alias, prior)
		op := applyJudgedArtistMerge(t, f)
		f.assertCount(t, 1, `SELECT count(*) FROM artist_assignment_overrides WHERE track_id=$1 AND key_id=$2 AND artist_id=$3 AND operation_id=$4`, f.track, key, f.primary, op)
		response := f.application.request(t, "PATCH", "/api/v1/artists/"+f.primary+"/name",
			map[string]any{"expected_revision": f.revision(t, f.primary), "mode": "set", "name": "存活艺人的新名称"}, &f.admin, idempotencyHeader(uuid.New()))
		if response.Code != 200 {
			t.Fatalf("艺人改名 HTTP %d %s", response.Code, response.Body)
		}
		rename := decodeJSONMap(t, response)["operation_id"].(string)
		mustExec(t, f.application, `DELETE FROM external_links WHERE source='musicbrainz' AND object_type='artist' AND object_id=$1`, f.primary)
		external := uuid.New()
		newLink := curationCApplyLinks(t, f.curationFixture, artistLinkRequest(f.a, f.primary, external))
		requireAPIError(t, f.revert(t, &f.admin, op, uuid.New()), 409, "revert_conflict")
		requireForcedRevert(t, f.curationFixture, op, uuid.New(), operations.ForcedRevertDetails{Forced: true})
		f.assertCount(t, 0, `SELECT count(*) FROM artist_overrides WHERE artist_id=$1`, f.alias)
		f.assertCount(t, 0, `SELECT count(*) FROM artist_name_bindings WHERE key_id=$1`, key)
		f.assertCount(t, 1, `SELECT count(*) FROM artist_assignment_overrides WHERE track_id=$1 AND key_id=$2 AND artist_id=$3 AND operation_id=$4`, f.track, key, f.alias, prior)
		f.assertCount(t, 1, `SELECT count(*) FROM artist_overrides WHERE artist_id=$1 AND display_name='存活艺人的新名称' AND name_operation_id=$2`, f.primary, rename)
		f.assertCount(t, 1, `SELECT count(*) FROM external_links WHERE object_id=$1 AND external_id=$2 AND operation_id=$3`, f.primary, external, newLink.OperationID)
	})
	for _, code := range []string{"artist_missing", "artist_redirect_changed", "later_artist_split"} {
		t.Run(code, func(t *testing.T) {
			f := newArtistMergeFixture(t)
			op := applyJudgedArtistMerge(t, f)
			switch code {
			case "artist_missing":
				// 正常接口保留身份；在隔离夹具里先解除外键引用，保留原操作的真实前后态。
				mustExec(t, f.application, `DELETE FROM operations_artist_targets WHERE artist_id=$1`, f.alias)
				mustExec(t, f.application, `UPDATE artist_name_keys SET initial_artist_id=$2 WHERE initial_artist_id=$1`, f.alias, f.primary)
				mustExec(t, f.application, `DELETE FROM artist_search_names WHERE source_artist_id=$1`, f.alias)
				mustExec(t, f.application, `DELETE FROM artist_profiles WHERE artist_id=$1`, f.alias)
				mustExec(t, f.application, `DELETE FROM artist_overrides WHERE artist_id=$1`, f.alias)
				mustExec(t, f.application, `DELETE FROM artists WHERE id=$1`, f.alias)
			case "artist_redirect_changed":
				f.manualMerge(t, f.third, f.primary)
				f.assertCount(t, 1, `SELECT count(*) FROM artist_overrides WHERE artist_id=$1 AND redirect_artist_id=$2`, f.alias, f.third)
			case "later_artist_split":
				sample := artistSamples{t: t, app: f.application}
				body := map[string]any{"mode": "aliases", "name_key_ids": []string{sample.key(f.alias)}}
				preview := f.postArtist(t, f.primary, "split-preview", body)
				body["basis"], body["expected_revision"] = preview["basis"], f.revision(t, f.primary)
				body["target"] = map[string]any{"kind": "restore", "artist_id": f.alias, "expected_revision": f.revision(t, f.alias)}
				f.postArtist(t, f.primary, "split", body)
			}
			requireForcedConflict(t, f.curationFixture, op, code)
		})
	}
}

func applyModelReleaseMerge(t *testing.T, f *curationFixture) string {
	t.Helper()
	f.enable(t)
	_, item := seedReleaseMergePair(t, f)
	conversation := modelConversation(t, f)
	item = modelClaim(t, f, conversation, item)
	preview, err := f.writer.PreviewReleaseMerge(t.Context(), item)
	requireCurationOK(t, err)
	ctx := curation.WithModelRun(t.Context(), &curation.ModelRun{ConversationID: conversation, Model: "test-model", ActorID: f.admin.id, PendingItemID: item.ID})
	merge := curation.ReleaseAutoMerge{ItemID: item.ID, Token: preview.Token, BatchID: f.batch(t, "model"),
		Key: uuid.New(), Source: curation.Source{Kind: "model", Provider: "test-model", Basis: "合成并入依据"}}
	var operation string
	requireLocalModelWrite(t, f.application, f.writer, func() {
		result, err := f.writer.MergeReleases(ctx, merge)
		requireCurationOK(t, err)
		operation = result.OperationID
	}, f.a, f.b)
	return operation
}

func testForcedReleaseMerge(t *testing.T) {
	t.Run("分组调整与HTTP入口", func(t *testing.T) {
		f := newCurationFixture(t)
		medium := programString(t, f.application, `SELECT id FROM media WHERE release_id=$1`, f.b)
		op := applyModelReleaseMerge(t, f)
		_, group := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: "新的分组", artist: "Artist A", tracks: []string{"present"}})
		f.join(t, f.a, 1, group)
		headers := idempotencyHeader(uuid.New())
		headers["X-Forced-Revert"] = "true"
		response := f.application.request(t, "POST", revertPath(op)+"?force=true", map[string]bool{"force": true}, &f.admin, headers)
		requireAPIError(t, response, 409, "revert_conflict")
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_merges WHERE operation_id=$1`, op)
		requireForcedRevert(t, f, op, uuid.New(), operations.ForcedRevertDetails{Forced: true})
		b3RequireCount(t, f.application, 0, `SELECT count(*) FROM release_merges WHERE operation_id=$1`, op)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM media WHERE id=$1 AND release_id=$2 AND origin_release_id IS NULL`, medium, f.b)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM releases WHERE id=$1 AND group_id=$2`, f.a, group)
	})
	for _, code := range []string{"later_claim", "later_merge", "source_has_media", "source_revision_changed"} {
		t.Run(code, func(t *testing.T) {
			f := newCurationFixture(t)
			op := applyModelReleaseMerge(t, f)
			switch code {
			case "later_claim":
				third, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: "待认领", artist: "Artist A", tracks: []string{"present"}})
				f.correct(t, third, 1, map[string]any{"label": setChange("认领厂牌")})
				mustExec(t, f.application, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, third)
				var preview governance.ClaimPreview
				getJSON(t, f.application, &f.admin, claimPreviewPath(f.a, third), &preview)
				response := f.application.request(t, "POST", claimPath(f.a), claimBody(preview.Revision, preview.SourceRevision, third, preview.Token), &f.admin, idempotencyHeader(uuid.New()))
				if response.Code != 200 {
					t.Fatalf("认领 HTTP %d %s", response.Code, response.Body)
				}
			case "later_merge":
				third, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: "第三张", artist: "Artist A", tracks: []string{"present"}})
				manualReleaseMerge(t, f, f.a, third)
			case "source_has_media":
				mustExec(t, f.application, `INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, uuid.New(), f.b)
			case "source_revision_changed":
				mustExec(t, f.application, `UPDATE releases SET edit_revision=edit_revision+1 WHERE id=$1`, f.b)
			}
			requireForcedConflict(t, f, op, code)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_merges m JOIN media d ON d.release_id=m.target_release_id AND d.origin_release_id=m.source_release_id
				WHERE m.operation_id=$1 AND m.target_release_id=$2 AND m.source_release_id=$3`, op, f.a, f.b)
		})
	}
	t.Run("增量恢复收藏和评分", func(t *testing.T) {
		f := newCurationFixture(t)
		mustExec(t, f.application, `INSERT INTO personal_favorite_state(user_id,revision) VALUES($1,1),($2,1) ON CONFLICT DO NOTHING`, f.admin.id, f.ordinary.id)
		save := func(user, group, title string, rating int) {
			t.Helper()
			mustExec(t, f.application, `INSERT INTO favorite_albums(user_id,group_id,saved_title,saved_artist) VALUES($1,$2,$3,'合成艺人')`, user, group, title)
			mustExec(t, f.application, `INSERT INTO rating_albums(user_id,group_id,saved_title,rating) VALUES($1,$2,$3,$4)`, user, group, title, rating)
		}
		check := func(user, group, title string, rating int) {
			t.Helper()
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM favorite_albums f JOIN rating_albums r USING(user_id,group_id)
				WHERE user_id=$1 AND group_id=$2 AND f.saved_title=$3 AND r.saved_title=$3 AND r.rating=$4`, user, group, title, rating)
		}
		save(f.admin.id, f.groupB, "并入前", 2)
		op := applyModelReleaseMerge(t, f)
		check(f.admin.id, f.groupA, "并入前", 2)
		save(f.admin.id, f.groupB, "后来在来源新增", 4)
		save(f.ordinary.id, f.groupA, "后来在目标新增", 5)
		requireForcedRevert(t, f, op, uuid.New(), operations.ForcedRevertDetails{})
		check(f.admin.id, f.groupB, "后来在来源新增", 4)
		check(f.ordinary.id, f.groupA, "后来在目标新增", 5)
		b3RequireCount(t, f.application, 0, `SELECT (SELECT count(*) FROM favorite_albums WHERE user_id=$1 AND group_id=$2)
			+(SELECT count(*) FROM rating_albums WHERE user_id=$1 AND group_id=$2)`, f.admin.id, f.groupA)
	})
}
