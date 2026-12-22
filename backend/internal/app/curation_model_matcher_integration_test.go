package app

import (
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func requireCurationOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func modelConversation(t *testing.T, f *curationFixture) string {
	t.Helper()
	c, err := runtime.NewStore(f.application.database).CreateCurationConversation(t.Context(), f.admin.id, "合成自动整理", "synthetic")
	requireCurationOK(t, err)
	return c.ID
}

func modelPending(t *testing.T, f *curationFixture, target, kind, digest string) curation.PendingItem {
	t.Helper()
	db := f.application.database
	item := curation.PendingItem{TargetID: target, Kind: kind, InputDigest: digest, RuleVersion: program.StoredRuleVersion,
		Evidence: []byte(`{"title":"合成资料"}`), Candidates: []byte(`[{"title":"外部资料"}]`), Conflicts: []byte(`["search_only"]`)}
	requireCurationOK(t, curation.UpsertPendingItem(t.Context(), db, item))
	id := programString(t, f.application, `SELECT id FROM curation_pending_items WHERE target_id=$1 AND kind=$2 AND status<>'resolved'`, target, kind)
	item, err := f.writer.PendingItem(t.Context(), id)
	requireCurationOK(t, err)
	return item
}

func modelDigest(t *testing.T, f *programFixture) string {
	t.Helper()
	evidence, err := catalog.LoadCurationEvidence(t.Context(), f.application.database, []string{f.a}, f.writer.ArtworkExists)
	requireCurationOK(t, err)
	if evidence[f.a].ID != f.a {
		t.Fatalf("没有找到可见发行 %s", f.a)
	}
	return program.ReleaseDigest(evidence[f.a])
}

func modelClaim(t *testing.T, f *curationFixture, conversation string, want curation.PendingItem) curation.PendingItem {
	t.Helper()
	if want.Kind == "release_match" || want.Kind == "recording_match" {
		// 规则 111 的调度器不再领取识别项。直接恢复旧会话已经领取的行，测试仍可使用的处理入口。
		mustExec(t, f.application, `UPDATE curation_pending_items SET status='in_progress',conversation_id=$2,
			claimed_at=now(),updated_at=now(),next_attempt_at=NULL WHERE id=$1 AND status IN ('waiting_model','waiting_route')`, want.ID, conversation)
		item, err := f.writer.PendingItem(t.Context(), want.ID)
		requireCurationOK(t, err)
		if item.Status != "in_progress" || item.ConversationID != conversation {
			t.Fatalf("合成旧识别项未绑定到会话：%+v", item)
		}
		return item
	}
	items, err := f.writer.ClaimPendingItems(t.Context(), conversation, time.Now(), 1)
	requireCurationOK(t, err)
	if len(items) != 1 || items[0].ID != want.ID {
		t.Fatalf("领取=%+v，期望 %s", items, want.ID)
	}
	return items[0]
}

func modelSuppressLink(t *testing.T, f *programFixture, objectType, objectID, externalID string) {
	t.Helper()
	tx, err := f.application.database.BeginTx(t.Context(), nil)
	requireCurationOK(t, err)
	defer tx.Rollback()
	requireCurationOK(t, curation.SuppressExternalLink(t.Context(), tx, objectType, objectID, "musicbrainz", externalID, "", f.admin.id))
	requireCurationOK(t, tx.Commit())
}
