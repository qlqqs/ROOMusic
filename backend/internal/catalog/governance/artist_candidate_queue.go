package governance

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/catalog"
)

type ArtistCandidateCounts struct {
	Name         int64 `json:"name"`
	SameExternal int64 `json:"same_external"`
	Identity     int64 `json:"identity"`
}

type ArtistCandidateQueue struct {
	Items      any                      `json:"items"`
	Pagination catalog.ArtistPagination `json:"pagination"`
	Summary    ArtistCandidateCounts    `json:"summary"`
}

const visibleCandidateArtistsSQL = `WITH visible_artists AS NOT MATERIALIZED (
 SELECT a.id FROM artists a JOIN artist_profiles p ON p.artist_id=a.id
 WHERE NOT EXISTS (SELECT FROM artist_overrides o WHERE o.artist_id=a.id AND o.redirect_artist_id IS NOT NULL)
 AND EXISTS (SELECT FROM artist_effective_credits c WHERE c.artist_id=a.id AND (
 EXISTS (SELECT FROM tracks t WHERE t.id=c.track_id AND t.source_status='present') OR
 EXISTS (SELECT FROM media m JOIN tracks t ON t.medium_id=m.id WHERE m.release_id=c.release_id AND t.source_status='present'))))`

// ReadArtistCandidateQueue 在同一快照中计算标签计数与当前页，名字计数只含待处理项。
func ReadArtistCandidateQueue(ctx context.Context, db *sql.DB, kind string, ignored bool, page, size int) (ArtistCandidateQueue, error) {
	result := ArtistCandidateQueue{Pagination: catalog.ArtistPagination{Page: page, PageSize: size}}
	if page < 1 || size < 1 || size > 100 || (kind != "name" && kind != "same_external" && kind != "identity") || (ignored && kind != "name") {
		return result, invalidArtistScope()
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err := checkCandidateReady(ctx, tx); err != nil {
		return result, err
	}
	if err := tx.QueryRowContext(ctx, sameExternalPairsSQL+" SELECT count(*) FROM pairs").Scan(&result.Summary.SameExternal); err != nil {
		return result, err
	}
	if err := tx.QueryRowContext(ctx, identityCandidatesSQL+" SELECT count(*) FROM candidates").Scan(&result.Summary.Identity); err != nil {
		return result, err
	}
	if kind != "name" || ignored {
		if err := tx.QueryRowContext(ctx, artistCandidatesGroupedSQL+" SELECT count(*) FROM grouped").Scan(&result.Summary.Name); err != nil {
			return result, err
		}
	}
	switch kind {
	case "name":
		names := catalog.ArtistPage[ArtistCandidate]{Items: []ArtistCandidate{}, Pagination: result.Pagination}
		if err := readNameCandidates(ctx, tx, &names, ignored); err != nil {
			return result, err
		}
		result.Pagination = names.Pagination
		result.Items = names.Items
		if !ignored {
			result.Summary.Name = names.Pagination.Total
		}
	case "same_external":
		result.Pagination.Total = result.Summary.SameExternal
		result.Items, err = readSameExternal(ctx, tx, page, size)
	case "identity":
		result.Pagination.Total = result.Summary.Identity
		result.Items, err = readIdentityCandidates(ctx, tx, page, size)
	}
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}
