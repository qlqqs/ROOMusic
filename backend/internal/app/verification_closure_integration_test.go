package app

import (
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLJudgeArtistCreditClosureAndRedo(t *testing.T) {
	for _, tc := range []struct {
		verdict, resolution string
		negativePairs       int
	}{
		{"undetermined", "kept", 0},
		{"different", "different", 1},
	} {
		t.Run(tc.resolution, func(t *testing.T) {
			f := newSchedulerFixture(t)
			f.configure(t, &f.admin)
			item, artist, _ := queueSchedulerCreditVerification(t, f)
			const initialReason = "首次核对合成署名"
			initial := f.next(t, false)
			replyAndWaitJudgeVerification(t, f, initial, curation.VerificationInput{ItemID: item, Verdict: tc.verdict, Reason: initialReason})
			modelWaitResolution(t, f, item, tc.resolution)
			requireNoVerificationSuggestions(t, f.curationFixture)
			b3RequireCount(t, f.application, tc.negativePairs, `SELECT count(*) FROM curation_artist_negative_pairs WHERE reason=$1`, initialReason)

			run := uuid.New()
			postRejudge(t, f.curationFixture, run, 1, 0)
			redo := f.next(t, false)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1
				AND evidence#>>'{redo,run}'=$2 AND evidence#>>'{redo,prior_resolution}'=$3`, item, run, tc.resolution)
			const reason = "新增资料仍无法确认同一身份"
			replyAndWaitJudgeVerification(t, f, redo, curation.VerificationInput{ItemID: item, Verdict: "undetermined", Reason: reason})
			modelWaitResolution(t, f, item, tc.resolution)
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND
				evidence#>>'{redo,prior_resolution}'=$2 AND evidence->>'decision_reason'=$3`, item, tc.resolution, reason)
			b3RequireCount(t, f.application, tc.negativePairs, `SELECT count(*) FROM curation_artist_negative_pairs WHERE reason=$1`, initialReason)
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM external_links WHERE object_type='artist' AND object_id=$1`, artist)
			requireNoVerificationSuggestions(t, f.curationFixture)
		})
	}
}

func TestPostgreSQLJudgeBlockedArtistMergeClosesAsKept(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	app := f.application
	track, _ := externalTrack(t, app, f.a)
	mustExec(t, app, `UPDATE tracks SET artist='合成甲团 / 合成乙团' WHERE id=$1`, track)
	publishSearch(t, app)
	left := programString(t, app, `SELECT id FROM artists WHERE initial_name='合成甲团'`)
	right := programString(t, app, `SELECT id FROM artists WHERE initial_name='合成乙团'`)
	b3RequireCount(t, app, 2, `SELECT count(DISTINCT position) FROM artist_effective_credits
		WHERE track_id=$1 AND role='track_artist' AND artist_id IN ($2,$3)`, track, left, right)
	item := queueJudgeArtistPair(t, f, f.a, "合成并列署名", left, right, "合成甲团", "合成乙团", uuid.New())
	f.enable(t)
	request := f.next(t, false)
	replyAndWaitJudgeVerification(t, f, request, curation.VerificationInput{ItemID: item, Verdict: "same", Reason: "模型认为是同一艺人的两个名字"})
	modelWaitResolution(t, f, item, "kept")
	reason := programString(t, app, `SELECT evidence->>'decision_reason' FROM curation_pending_items WHERE id=$1`, item)
	if !strings.Contains(reason, "并列署名") {
		t.Fatalf("应记录拦截依据，实际理由 %q", reason)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM operations WHERE operation_type='artist_merge'`)
	requireNoVerificationSuggestions(t, f.curationFixture)
}

func requireNoVerificationSuggestions(t *testing.T, f *curationFixture) {
	t.Helper()
	var page struct {
		Items   []struct{ Kind string }
		Summary struct{ Identity int }
	}
	getJSON(t, f.application, &f.admin, artistCandidateURL+"?kind=identity", &page)
	if page.Summary.Identity != 0 || len(page.Items) != 0 {
		t.Fatalf("已结案项仍出现在身份建议列表：%+v", page)
	}
}
