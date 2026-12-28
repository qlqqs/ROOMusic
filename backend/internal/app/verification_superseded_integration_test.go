package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/curation/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func shelveArtistCredit(t *testing.T, f *programFixture, id string) {
	t.Helper()
	mustExec(t, f.application, `UPDATE curation_pending_items SET status='shelved',claimed_at=NULL,
		model_stop_code='no_result',shelved_reason='模型没给出结果',shelved_reason_en='The model returned no result.',
		evidence=evidence||'{"rejudge":true}'::jsonb WHERE id=$1`, id)
}

func linkCreditArtist(t *testing.T, f *programFixture, artist, mbid string) {
	t.Helper()
	mustExec(t, f.application, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
		VALUES(gen_random_uuid(),'musicbrainz','artist',$1,$2,'artist_credit','certain')`, artist, mbid)
}

func otherCreditArtist(t *testing.T, f *programFixture) string {
	t.Helper()
	id := uuid.New()
	mustExec(t, f.application, `INSERT INTO artists(id,initial_name) VALUES($1,'合成乐团别名')`, id)
	return id
}

func requireCreditClosed(t *testing.T, f *programFixture, id, resolution string) {
	t.Helper()
	proposal := "stale"
	if resolution == "already_linked" {
		proposal = "accepted"
	}
	f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='resolved' AND resolution=$2
		AND resolved_at IS NOT NULL AND decision_operation_id IS NULL AND shelved_reason IS NULL AND shelved_reason_en IS NULL
		AND model_stop_code IS NULL AND conversation_id IS NULL AND claimed_at IS NULL AND next_attempt_at IS NULL
		AND NOT (evidence ? 'rejudge') AND evidence#>>'{decision_reason,zh-CN}'<>'' AND evidence#>>'{decision_reason,en}'<>''`, id, resolution)
	f.assertCount(t, 1, `SELECT count(*) FROM curation_artist_credit_proposals WHERE id=$1 AND status=$2`, id, proposal)
	f.assertCount(t, 0, `SELECT count(*) FROM curation_verification_decisions WHERE pending_item_id=$1`, id)
}

func requireCreditMerge(t *testing.T, f *programFixture, artist, other string) {
	t.Helper()
	f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE kind='verify_artist_merge' AND status='waiting_model'
		AND identity_artist_a=$1 AND identity_artist_b=$2`, artist, other)
}

func sweepArtistCredits(t *testing.T, f *programFixture, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	count, err := f.writer.CloseSupersededCreditItems(ctx)
	requireCurationOK(t, err)
	if count != want {
		t.Fatalf("清扫结案 %d 项，期望 %d 项", count, want)
	}
}

func TestPostgreSQLVerificationSupersededAlreadyLinked(t *testing.T) {
	f := newArtistProgram(t)
	item, artist, mbid := claimedArtistCredit(t, f)
	shelveArtistCredit(t, f, item.ID)
	mustExec(t, f.application, `INSERT INTO curation_model_exceptions(pending_item_id,tool,input,preview,provider,reason_code,status)
		VALUES($1,'submit_verification','{}','{}','synthetic','no_evidence','open')`, item.ID)
	other := otherCreditArtist(t, f)
	linkCreditArtist(t, f, other, mbid)
	linkCreditArtist(t, f, artist, strings.ToUpper(mbid))

	sweepArtistCredits(t, f, 1)
	requireCreditClosed(t, f, item.ID, "already_linked")
	requireCreditMerge(t, f, artist, other)
	f.assertCount(t, 1, `SELECT count(*) FROM curation_model_exceptions WHERE pending_item_id=$1
		AND status='superseded' AND decided_at IS NOT NULL`, item.ID)
	f.assertCount(t, 1, `SELECT count(*) FROM external_links WHERE object_type='artist' AND object_id=$1
		AND source='musicbrainz' AND external_id=$2 AND operation_id IS NULL`, artist, strings.ToUpper(mbid))
	var page struct {
		Items []struct {
			Identity struct {
				ID string `json:"pending_item_id"`
			}
		}
	}
	getJSON(t, f.application, &f.admin, artistCandidateURL+"?kind=identity", &page)
	for _, row := range page.Items {
		if row.Identity.ID == item.ID {
			t.Fatalf("已结案的署名核对项 %s 仍在待处理列表", item.ID)
		}
	}
}

func TestPostgreSQLVerificationSupersededStale(t *testing.T) {
	for _, reason := range []string{"其他对应", "艺人重定向", "提案失效", "历史未定", "撤销过同一对应"} {
		t.Run(reason, func(t *testing.T) {
			f := newArtistProgram(t)
			item, artist, mbid := claimedArtistCredit(t, f)
			shelveArtistCredit(t, f, item.ID)
			switch reason {
			case "撤销过同一对应":
				modelSuppressLink(t, f, "artist", artist, mbid)
			case "艺人重定向":
				mustExec(t, f.application, `INSERT INTO artist_overrides(artist_id,redirect_artist_id) VALUES($1,$2)`, artist, otherCreditArtist(t, f))
			case "提案失效":
				mustExec(t, f.application, `UPDATE curation_artist_credit_proposals SET status='stale' WHERE id=$1`, item.ID)
			case "历史未定":
				mustExec(t, f.application, `UPDATE curation_pending_items SET status='resolved',resolution='undetermined',resolved_at=now(),
					shelved_reason=NULL,shelved_reason_en=NULL,model_stop_code=NULL WHERE id=$1`, item.ID)
				linkCreditArtist(t, f, artist, uuid.New())
			case "其他对应":
				linkCreditArtist(t, f, artist, uuid.New())
			}
			sweepArtistCredits(t, f, 1)
			requireCreditClosed(t, f, item.ID, "stale")
		})
	}
}

func TestPostgreSQLVerificationSupersededSkipped(t *testing.T) {
	for _, reason := range []string{"依据有效", "处理中", "其他事务已锁定"} {
		t.Run(reason, func(t *testing.T) {
			f := newArtistProgram(t)
			item, artist, mbid := claimedArtistCredit(t, f)
			if reason != "处理中" {
				shelveArtistCredit(t, f, item.ID)
			}
			if reason != "依据有效" {
				linkCreditArtist(t, f, artist, mbid)
			}
			if reason == "其他事务已锁定" {
				tx, err := f.application.database.BeginTx(t.Context(), nil)
				requireCurationOK(t, err)
				defer tx.Rollback()
				var id string
				requireCurationOK(t, tx.QueryRowContext(t.Context(), `SELECT id FROM curation_pending_items WHERE id=$1 FOR UPDATE`, item.ID).Scan(&id))
			}
			snapshot := func() string {
				return programString(t, f.application, `SELECT jsonb_build_array(i,p)::text FROM curation_pending_items i
					JOIN curation_artist_credit_proposals p ON p.id=i.id WHERE i.id=$1`, item.ID)
			}
			before := snapshot()
			sweepArtistCredits(t, f, 0)
			if after := snapshot(); before != after {
				t.Fatalf("清扫改变了核对项或提案，原为 %s，现为 %s", before, after)
			}
		})
	}
}

func TestPostgreSQLVerificationSupersededHTTP(t *testing.T) {
	for _, resolution := range []string{"already_linked", "stale"} {
		for _, verdict := range []string{"same", "different"} {
			t.Run(resolution+"/"+verdict, func(t *testing.T) {
				f := newArtistProgram(t)
				item, artist, mbid := claimedArtistCredit(t, f)
				shelveArtistCredit(t, f, item.ID)
				if resolution == "stale" {
					mbid = uuid.New()
				}
				linkCreditArtist(t, f, artist, mbid)
				key, other := uuid.New(), uuid.New()
				for _, k := range []string{key, key, other} {
					r := postVerificationDecision(t, f.curationFixture, item.ID, k, verdict, "核对合成署名")
					requireStewardAPIStatus(t, r, http.StatusOK)
					requireExternalJSON(t, r.Body.Bytes(), map[string]string{"pending_item_id": item.ID, "resolution": resolution})
				}
				requireCreditClosed(t, f, item.ID, resolution)
				f.assertCount(t, 0, `SELECT count(*) FROM operations WHERE idempotency_key IN ($1,$2)`, key, other)
				f.assertCount(t, 0, `SELECT count(*) FROM curation_artist_negative_pairs`)
			})
		}
	}
}

func TestPostgreSQLVerificationSupersededModel(t *testing.T) {
	for _, stage := range []string{"预检前", "预检后写入前", "其他对应", "写入前撤销过"} {
		t.Run(stage, func(t *testing.T) {
			f := newArtistProgram(t)
			item, artist, mbid := claimedArtistCredit(t, f)
			other := otherCreditArtist(t, f)
			linkCreditArtist(t, f, other, mbid)
			want, attempts := "already_linked", item.Attempts+1
			beforeWrite := func() { linkCreditArtist(t, f, artist, mbid) }
			switch stage {
			case "预检前":
				linkCreditArtist(t, f, artist, mbid)
			case "其他对应":
				linkCreditArtist(t, f, artist, uuid.New())
				want, attempts = "stale", item.Attempts
			case "写入前撤销过":
				want, attempts = "stale", item.Attempts
				beforeWrite = func() { modelSuppressLink(t, f, "artist", artist, mbid) }
			}
			// 预检通过后才申请批次，在此模拟其他操作抢先建立或撤销对应。
			result := submitModelVerification(t, f, item, "same", beforeWrite)
			requireExternalJSON(t, result, map[string]string{"status": want})
			requireCreditClosed(t, f, item.ID, want)
			f.assertCount(t, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND attempts=$2`, item.ID, attempts)
			if want == "already_linked" {
				requireCreditMerge(t, f, artist, other)
			}
		})
	}
}

// submitModelVerification 以后台模型的身份提交一项已领取的核对；beforeWrite 在预检之后、写入之前执行。
func submitModelVerification(t *testing.T, f *programFixture, item curation.PendingItem, verdict string, beforeWrite func()) json.RawMessage {
	t.Helper()
	ctx := curation.WithModelConfig(t.Context(), "synthetic")
	ctx = curation.WithModelRun(ctx, &curation.ModelRun{
		ConversationID: item.ConversationID, Model: "synthetic", ActorID: f.admin.id, PendingItemID: item.ID,
		Batch: func(context.Context) (string, error) {
			if beforeWrite != nil {
				beforeWrite()
			}
			return f.batch(t, "model"), nil
		},
	})
	caller := tool.Caller{Source: tool.SourceCuration, ConversationID: item.ConversationID,
		User: identity.User{ID: f.admin.id, Role: "admin"}, IdempotencyKey: uuid.New()}
	input := modelToolInput(t, map[string]any{"item_id": item.ID, "verdict": verdict, "reason": "合成异名"})
	matcher := program.NewModelMatcher(f.application.database, f.writer, f.gate)
	for _, def := range stewardtools.StewardTools(f.writer, matcher) {
		if def.Name == "submit_verification" {
			result, err := def.Handler(ctx, caller, input)
			requireCurationOK(t, err)
			return result
		}
	}
	t.Fatal("未注册 submit_verification 工具")
	return nil
}
