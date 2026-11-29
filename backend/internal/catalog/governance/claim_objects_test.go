package governance

import (
	"slices"
	"testing"
)

func TestClaimFieldReviewPlanUsesDestinationKey(t *testing.T) {
	const oldTrack, newTrack, otherTrack = "old-track", "new-track", "other-track"
	oldKey, newKey := "uncertain:"+oldTrack+":title", "uncertain:"+newTrack+":title"
	releaseKey := "model_rejected:model_output"
	unmatchedKey := "model_unverified:" + otherTrack + ":artist"
	snapshot := claimSnapshot{
		Source: claimSide{Reviews: map[string]claimReviewState{
			IssueGrouping: {}, oldKey: {}, releaseKey: {}, unmatchedKey: {},
		}},
		Target: claimSide{Reviews: map[string]claimReviewState{newKey: {}}},
		Pairs:  map[string]string{oldTrack: newTrack},
	}
	items := snapshot.reviewItems()
	keys := make([]string, len(items))
	for i, item := range items {
		keys[i] = item.Issue
	}
	if !slices.Equal(keys, []string{IssueGrouping, releaseKey, unmatchedKey, oldKey}) {
		t.Fatalf("核对计划顺序=%v", keys)
	}
	if got := items[1]; got.Action != ClaimActionMove || got.Track != "" || got.targetIssue() != releaseKey {
		t.Errorf("发行字段核对=%+v", got)
	}
	if got := items[2]; got.Action != ClaimActionSkip || got.Reason != ClaimSkipNoMatchingTrack || got.ToIssue != "" {
		t.Errorf("没有配对的曲目核对=%+v", got)
	}
	if got := items[3]; got.Action != ClaimActionSkip || got.Reason != ClaimSkipTargetHasReview || got.targetIssue() != newKey {
		t.Errorf("同键已占用的曲目核对=%+v", got)
	}
}

func TestClaimPreviewTokenIncludesTrackAndObjectIdentity(t *testing.T) {
	item := ClaimItem{Kind: ClaimKindSuppression, Object: "track", Subject: "title", ValueHash: "a",
		Track: "old-track", ToTrack: "new-track", Action: ClaimActionMove, identity: "marker-a"}
	snapshot := claimSnapshot{Tracks: map[string]claimTrackInfo{"old-track": {Revision: 1}, "new-track": {Revision: 2}}}
	plan := claimPlan{Items: []ClaimItem{item}}
	initial := snapshot.token(plan)
	for _, tc := range []struct {
		name   string
		change func(*ClaimItem)
	}{
		{"目标曲目", func(i *ClaimItem) { i.ToTrack = "another-track" }},
		{"动作和原因", func(i *ClaimItem) { i.Action, i.Reason = ClaimActionSkip, ClaimSkipTargetHasSuppression }},
		{"标记值", func(i *ClaimItem) { i.ValueHash = "b" }},
		{"同键标记编号", func(i *ClaimItem) { i.identity = "marker-b" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan.Items[0] = item
			tc.change(&plan.Items[0])
			if snapshot.token(plan) == initial {
				t.Fatal("修改计划后令牌仍相同")
			}
		})
	}
	plan.Items[0] = item
	plan.Items[0].TrackTitle = "曲目改名"
	if snapshot.token(plan) != initial {
		t.Fatal("展示曲名改变了令牌")
	}
}
