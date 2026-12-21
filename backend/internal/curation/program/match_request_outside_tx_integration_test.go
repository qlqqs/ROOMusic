package program

import (
	"context"
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

// lockProbeFinder 是 MusicBrainz 替身：处理请求时另开连接尝试拿同一发行的选择串行锁，拿不到说明请求发生在持锁的事务里。
// during 在请求期间执行，用来模拟并发改动。
type lockProbeFinder struct {
	*b3MatchFinder
	t       *testing.T
	db      *sql.DB
	release string
	during  func()
	calls   int
}

func (p *lockProbeFinder) ReleaseByID(ctx context.Context, id string) (sources.Release, error) {
	p.calls++
	tx, err := p.db.BeginTx(ctx, nil)
	requirePendingRefreshOK(p.t, err)
	var free bool
	requirePendingRefreshOK(p.t, tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,1))`, p.release).Scan(&free))
	requirePendingRefreshOK(p.t, tx.Rollback())
	if !free {
		p.t.Errorf("请求 MusicBrainz 时，本应用仍在事务里持有发行 %s 的选择串行锁", p.release)
	}
	if p.during != nil {
		p.during()
	}
	return p.b3MatchFinder.ReleaseByID(ctx, id)
}

// L6：人工选定冲突候选与按 MusicBrainz 编号对应时，网络请求在事务外进行；请求期间状态被改掉时写入前的核对仍拒绝；
// 同键重放读收据，不再请求来源。
func TestPostgreSQLSelectedRequestsHoldNoTransaction(t *testing.T) {
	setup := func(t *testing.T) (pendingRefreshFixture, string, sources.Release, curation.MatchChoice, *lockProbeFinder, *ModelMatcher) {
		t.Helper()
		f := newPendingRefreshFixture(t)
		_, err := f.writer.SetSettings(t.Context(), f.adminID, true)
		requirePendingRefreshOK(t, err)
		local, remote := selectedSubsetAlbum(2, 2)
		remote.ID = uuid.New()
		release, _ := selectedAlbumInPostgres(t, f, local, &remote)
		conflict := uncertain(newMatch("album", "search"), "title_artist_mismatch")
		conflict.Candidates = []Candidate{releaseCandidate("search", remote)}
		choice := saveSelectedConflict(t, f, release, conflict)
		finder := &lockProbeFinder{b3MatchFinder: &b3MatchFinder{releases: map[string]sources.Release{remote.ID: remote}}, t: t, db: f.db, release: release}
		gate := curation.NewSources(f.db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: finder})
		return f, release, remote, choice, finder, NewModelMatcher(f.db, f.writer, gate)
	}

	t.Run("SelectMatch", func(t *testing.T) {
		f, release, remote, choice, finder, matcher := setup(t)
		out, err := matcher.SelectMatch(t.Context(), release, f.adminID, uuid.New(), choice)
		requirePendingRefreshOK(t, err)
		if out.Status != "matched" || out.Selection == nil || out.Selection.ExternalID != remote.ID || finder.calls != 1 {
			t.Fatalf("应选定所选候选且只请求一次详情，实际 %+v，请求 %d 次", out, finder.calls)
		}
	})

	t.Run("SelectMatch 请求期间快照被替换", func(t *testing.T) {
		f, release, _, choice, finder, matcher := setup(t)
		finder.during = func() {
			f.exec(t, `UPDATE curation_release_match_results SET snapshot_id=$2 WHERE release_id=$1`, release, uuid.New())
		}
		var recordsBefore int
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM operations`).Scan(&recordsBefore))
		out, err := matcher.SelectMatch(t.Context(), release, f.adminID, uuid.New(), choice)
		requireSelectedRejection(t, err, "item_stale")
		if out.Selection != nil || finder.calls != 1 {
			t.Fatalf("请求期间状态被替换后应拒绝，实际 %+v，请求 %d 次", out, finder.calls)
		}
		var links, records int
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM external_links),(SELECT count(*) FROM operations)`).Scan(&links, &records))
		if links != 0 || records != recordsBefore {
			t.Fatalf("拒绝后不应写入对应，实际 %d 条链接、%d 条操作记录", links, records)
		}
	})

	t.Run("SelectExternal 与重放", func(t *testing.T) {
		f, release, remote, _, finder, matcher := setup(t)
		in := ExternalMatchInput{ReleaseID: release, Entity: "release", MBID: remote.ID}
		preview, err := matcher.PreviewConflictExternal(t.Context(), in, f.adminID)
		requirePendingRefreshOK(t, err)
		if preview.MatchedMBID != remote.ID || finder.calls != 1 {
			t.Fatalf("预览应请求一次详情，实际 %+v，请求 %d 次", preview, finder.calls)
		}
		key := uuid.New()
		out, err := matcher.SelectExternal(t.Context(), in, f.adminID, key, operations.Origin{Source: "web"}, uuid.New())
		requirePendingRefreshOK(t, err)
		if out.MatchedMBID != remote.ID || finder.calls != 2 {
			t.Fatalf("应对应所选发行并请求一次详情，实际 %+v，累计请求 %d 次", out, finder.calls)
		}
		replay, err := matcher.SelectExternal(t.Context(), in, f.adminID, key, operations.Origin{Source: "web"}, uuid.New())
		requirePendingRefreshOK(t, err)
		if replay.OperationID != out.OperationID || finder.calls != 2 {
			t.Fatalf("同键重放应返回原结果且不再请求来源，实际 %+v，累计请求 %d 次", replay, finder.calls)
		}
	})
}
