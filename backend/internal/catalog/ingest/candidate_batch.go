package ingest

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
)

// FinishCandidateBatch 在统一投影发布后取反馈后快照，二者都在扫描批事务内完成。
func FinishCandidateBatch(ctx context.Context, tx *sql.Tx, saved []SavedCandidate, feedback *ScanFeedback) error {
	if len(saved) == 0 {
		return nil
	}
	changes := make([]projections.Changes, 0, len(saved))
	var artistNames, artistReleases []string
	for _, c := range saved {
		artistNames = append(artistNames, c.artistNames...)
		artistReleases = append(artistReleases, c.Changes.ArtistReleases...)
		changes = append(changes, c.Changes)
	}
	shared, err := sharedArtistReleases(ctx, tx, artistReleases, artistNames)
	if err != nil {
		return err
	}
	changes = append(changes, projections.Changes{ArtistReleases: shared})
	if err := projections.Refresh(ctx, tx, projections.Union(changes)); err != nil {
		return err
	}
	return feedback.finishBatch(ctx, tx)
}
