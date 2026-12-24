package program

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
	"github.com/qlqq/roomusic/backend/internal/curation"
)

func TestPostgreSQLQueueProjectionRecoversLocalPendingConflict(t *testing.T) {
	requirePendingRefreshOK(t, textnorm.LoadEmbedded())
	for _, test := range []struct {
		name string
		size int
	}{
		{"发行页", 2},
		{"全库投影", pageSize},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newPendingRefreshFixture(t)
			ctx := t.Context()
			requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
			_, err := f.writer.SetSettings(ctx, f.adminID, true)
			requirePendingRefreshOK(t, err)
			w := NewWorker(f.db, f.writer, curation.NewSources(f.db), func(context.Context) (bool, error) { return false, nil }, nil, Options{})
			opts, err := w.projectionOptions(ctx)
			requirePendingRefreshOK(t, err)

			a, trackA := f.release(t, "合成甲", "合成艺人")
			b, trackB := f.release(t, "合成乙", "合成艺人")
			if b < a {
				a, b = b, a
				trackA, trackB = trackB, trackA
			}
			f.exec(t, `UPDATE releases SET created_at='2000-01-01T00:00:00Z' WHERE id=$1`, a)
			var old catalog.CurationCursor
			old.ID = a
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT created_at FROM releases WHERE id=$1`, a).Scan(&old.AddedAt))
			setQueueLocalPendingInputs(t, f, a, trackA, "合成/关联/")
			requirePendingRefreshOK(t, w.projectReleasePage(ctx, []catalog.CurationCursor{old}, opts))
			var stale string
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT id::text FROM curation_pending_items
 WHERE target_id=$1 AND kind='local_cleanup' AND status='waiting_model' AND member_release_ids=to_jsonb(ARRAY[$1::text])`, a).Scan(&stale))

			setQueueLocalPendingInputs(t, f, b, trackB, "合成/关联/")
			other, otherTrack := f.release(t, "合成无关发行", "无关艺人")
			setQueueLocalPendingInputs(t, f, other, otherTrack, "合成/无关/")
			for i := range test.size - 2 {
				f.release(t, fmt.Sprintf("合成分页发行 %d", i), "分页艺人")
			}
			page, err := catalog.PageCurationReleases(ctx, f.db, nil, test.size)
			requirePendingRefreshOK(t, err)
			includes := func(id string) bool {
				return slices.ContainsFunc(page, func(row catalog.CurationCursor) bool { return row.ID == id })
			}
			if len(page) != test.size || includes(a) || !includes(b) || !includes(other) {
				t.Fatalf("首批 %d 张发行应包含 B 和无关发行，并将 A 留给下一页，实际有 %d 张", test.size, len(page))
			}

			if test.size == pageSize {
				if err := w.refreshQueueProjection(ctx); err != nil {
					t.Fatalf("全库投影: %v", err)
				}
			} else if err := w.projectReleasePage(ctx, page, opts); err != nil {
				t.Fatalf("投影发行页: %v", err)
			}

			var pending, work, current, closed bool
			requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT
 EXISTS(SELECT FROM curation_pending_items WHERE target_id=$1 AND kind='local_cleanup' AND status='waiting_model'),
 EXISTS(SELECT FROM curation_work_states WHERE subject='release' AND target_id=$1),
 EXISTS(SELECT FROM curation_pending_items WHERE target_id=$2 AND kind='local_cleanup' AND status='waiting_model'
  AND member_release_ids=to_jsonb(ARRAY[$2::text,$3::text])),
 EXISTS(SELECT FROM curation_pending_items WHERE id=$4 AND status='resolved' AND resolution='inputs_changed')`, other, a, b, stale).
				Scan(&pending, &work, &current, &closed))
			if !pending || !work || !current || !closed {
				t.Fatalf("提交状态不完整：无关待整理项=%t，无关工作状态=%t，当前范围=%t，旧项已结束=%t", pending, work, current, closed)
			}
		})
	}
}

func setQueueLocalPendingInputs(t *testing.T, f pendingRefreshFixture, release, track, directory string) {
	t.Helper()
	f.exec(t, `UPDATE tracks SET relative_path=$2||relative_path
 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release, directory)
	f.exec(t, `DELETE FROM catalog_field_layers WHERE track_id=$1 AND field='track_number'`, track)
}
