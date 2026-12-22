package program

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

type pendingSearchFinder struct {
	b3MatchFinder
	recordingSearch   []sources.Recording
	recordingSearches int
	completePage      bool
}

func (f *pendingSearchFinder) SearchRecordings(context.Context, sources.RecordingQuery) ([]sources.Recording, error) {
	f.recordingSearches++
	return f.recordingSearch, nil
}

func (f *pendingSearchFinder) SearchReleasePage(ctx context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	rows, err := f.SearchReleases(ctx, sources.ReleaseQuery{Title: q.Title, Artist: q.Artist, TrackCount: q.TrackCount})
	info := curation.PageInfo{}
	if f.completePage {
		count, offset := len(rows), 0
		info = curation.PageInfo{Count: &count, Offset: &offset, Limit: 100, Returned: count, Complete: true}
	}
	return curation.ReleasePage{Items: rows, PageInfo: info}, err
}

type shelvedPendingFixture struct {
	pendingRefreshFixture
	finder          *pendingSearchFinder
	worker          *Worker
	matcher         *ModelMatcher
	remote          sources.Release
	releaseID, kind string
}

func newShelvedPendingFixture(t *testing.T, kind string) shelvedPendingFixture {
	t.Helper()
	f := newPendingRefreshFixture(t)
	_, err := f.writer.SetSettings(t.Context(), f.adminID, true)
	requirePendingRefreshOK(t, err)
	f.exec(t, `UPDATE curation_settings SET model='synthetic' WHERE id=1`)
	_, remote := b3Album(2)
	remote.ID, remote.Group.ID, remote.Artists[0].ArtistID = uuid.New(), uuid.New(), uuid.New()
	for i := range remote.Media[0].Tracks {
		remote.Media[0].Tracks[i].ID, remote.Media[0].Tracks[i].RecordingID = uuid.New(), uuid.New()
	}
	releaseID, trackID := f.release(t, remote.Title, remote.Artists[0].Name)
	if kind == "recording_match" {
		f.exec(t, "UPDATE releases SET candidate_kind='loose_unknown' WHERE id=$1", releaseID)
		f.exec(t, "UPDATE tracks SET source_status='missing' WHERE medium_id=(SELECT medium_id FROM tracks WHERE id=$1) AND id<>$1", trackID)
	}
	finder := &pendingSearchFinder{b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{remote.ID: remote}}}
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder,
	})
	return shelvedPendingFixture{
		pendingRefreshFixture: f, finder: finder, matcher: NewModelMatcher(f.db, f.writer, gate),
		worker: NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil, Options{}),
		remote: remote, releaseID: releaseID, kind: kind,
	}
}

func (f shelvedPendingFixture) load(t *testing.T, id string) curation.PendingItem {
	t.Helper()
	item, err := f.writer.PendingItem(t.Context(), id)
	requirePendingRefreshOK(t, err)
	return item
}

func (f shelvedPendingFixture) pending(t *testing.T) curation.PendingItem {
	t.Helper()
	var id string
	err := f.db.QueryRowContext(t.Context(), "SELECT id FROM curation_pending_items WHERE target_id=$1 AND kind=$2 AND status<>'resolved'", f.releaseID, f.kind).Scan(&id)
	requirePendingRefreshOK(t, err)
	return f.load(t, id)
}

func (f shelvedPendingFixture) seedLegacyMatchItem(t *testing.T, candidates []Candidate) curation.PendingItem {
	t.Helper()
	state := testQueueWorkState(t, f.worker, "release", f.releaseID)
	requirePendingRefreshOK(t, curation.UpsertPendingItem(t.Context(), f.db, curation.PendingItem{
		TargetID: f.releaseID, Kind: f.kind, RuleVersion: StoredRuleVersion, MatchRuleVersion: MatchRuleVersion - 1,
		InputDigest: state.InputDigest, IdentityDigest: state.IdentityDigest, Route: "select",
		Evidence: jsonValue(map[string]string{"method": "search"}), Candidates: jsonValue(candidates),
	}))
	return f.claim(t, f.releaseID, f.kind)
}

func requirePendingCandidates(t *testing.T, item curation.PendingItem, wantIDs ...string) {
	t.Helper()
	var candidates []Candidate
	requirePendingRefreshOK(t, json.Unmarshal(item.Candidates, &candidates))
	var gotIDs []string
	for _, candidate := range candidates {
		gotIDs = append(gotIDs, candidate.ExternalID)
	}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("待定项 %s 的候选 ID 为 %v，期望 %v", item.ID, gotIDs, wantIDs)
	}
}

func TestPostgreSQLCurationShelvedReopensOnNewCandidates(t *testing.T) {
	for _, kind := range []string{"release_match", "recording_match"} {
		for _, change := range []string{"候选新增", "候选换序", "证据改变"} {
			t.Run(kind+"/"+change, func(t *testing.T) {
				f := newShelvedPendingFixture(t, kind)
				ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
				defer cancel()
				firstID, secondID := uuid.New(), uuid.New()
				if secondID < firstID {
					firstID, secondID = secondID, firstID
				}
				f.finder.search = []sources.Release{{ID: firstID, Title: "第一个发行"}, {ID: secondID, Title: "第二个发行"}}
				f.finder.recordingSearch = []sources.Recording{{ID: firstID, Title: "第一段录音"}, {ID: secondID, Title: "第二段录音"}}
				requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
				var candidates []Candidate
				if kind == "release_match" {
					candidates = releaseCandidates("search", f.finder.search)
				} else {
					candidates = recordingCandidates("search", f.finder.recordingSearch)
				}
				claimed := f.seedLegacyMatchItem(t, candidates)
				requirePendingCandidates(t, claimed, firstID, secondID)
				requirePendingRefreshOK(t, f.writer.ShelvePendingItem(ctx, claimed.ID, claimed.ConversationID, "搜索候选不足以确认"))

				switch change {
				case "候选新增":
					f.finder.search = append(f.finder.search, sources.Release{ID: uuid.New(), Title: "新增发行"})
					f.finder.recordingSearch = append(f.finder.recordingSearch, sources.Recording{ID: uuid.New(), Title: "新增录音"})
				case "候选换序":
					slices.Reverse(f.finder.search)
					slices.Reverse(f.finder.recordingSearch)
				case "证据改变":
					if kind == "release_match" {
						f.exec(t, "UPDATE releases SET title='新专辑标题',curation_member_signature=decode(repeat('01',32),'hex') WHERE id=$1", f.releaseID)
					} else {
						f.exec(t, "UPDATE tracks SET title='新录音标题',source_modified_at=now() WHERE source_status='present' AND medium_id IN (SELECT id FROM media WHERE release_id=$1)", f.releaseID)
					}
				}
				f.exec(t, "UPDATE curation_work_states SET requery_match_version=$2,needs_work=true WHERE subject='release' AND target_id=$1", f.releaseID, MatchRuleVersion)
				requirePendingRefreshOK(t, f.worker.walk(ctx, false, nil, false))
				got := f.load(t, claimed.ID)
				if got.Status != "resolved" || got.Resolution == nil || *got.Resolution != "superseded" {
					t.Fatalf("投影应结清旧识别项：%+v", got)
				}
				requirePendingCandidates(t, got, firstID, secondID)
				var count int
				requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM curation_pending_items
					WHERE target_id=$1 AND kind=$2`, f.releaseID, kind).Scan(&count))
				state := testQueueWorkState(t, f.worker, "release", f.releaseID)
				if count != 1 || state.RequeryMatchVersion != 0 || f.finder.searches+f.finder.recordingSearches < 2 {
					t.Fatalf("应消费补查且不生成新识别项，项数 %d，状态 %+v", count, state)
				}
			})
		}
	}

}
