package governance

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

func (g *ArtistGovernance) MergeExecutor(request ArtistMergeRequest) operations.Executor {
	return func(ctx context.Context, tx *sql.Tx, operationID string) (operations.Outcome, error) {
		if err := request.Normalize(); err != nil {
			return operations.Outcome{}, err
		}
		if err := lockArtistCatalog(ctx, tx); err != nil {
			return operations.Outcome{}, err
		}
		if request.ArtistID == request.SourceArtistID {
			return operations.Outcome{}, operations.Conflict("same_artist", i18n.T("不能合并同一位艺人。", "You can't merge an artist with themselves."))
		}
		identities, err := lockArtists(ctx, tx, request.ArtistID, request.SourceArtistID)
		if err != nil {
			return operations.Outcome{}, err
		}
		target, source := identities[request.ArtistID], identities[request.SourceArtistID]
		if err := checkArtist(target, request.ExpectedRevision, false); err != nil {
			return operations.Outcome{}, err
		}
		if err := checkArtist(source, request.SourceExpectedRevision, false); err != nil {
			return operations.Outcome{}, err
		}
		return g.mergeLocked(ctx, tx, operationID, target, source)
	}
}

type artistMergeScope struct {
	before                              artistRecordState
	redirects, releases, sourceReleases []string
	nameCount, sourceTracks             int
}

func planArtistMerge(ctx context.Context, tx *sql.Tx, target, source artistIdentity) (artistMergeScope, error) {
	before, err := loadArtistMappings(ctx, tx, source.ID)
	if err != nil {
		return artistMergeScope{}, err
	}
	nameKeys := map[string]bool{}
	for _, binding := range before.Bindings {
		nameKeys[binding.KeyID] = true
	}
	for _, assignment := range before.Assignments {
		nameKeys[assignment.KeyID] = true
	}
	if len(nameKeys) > maxArtistBindings {
		return artistMergeScope{}, artistScopeTooLarge()
	}
	before.Artists = []artistIdentity{target, source}
	// 更早身份一并扁平化；保留它们自己的显示名覆盖和人工版本。
	rows, err := tx.QueryContext(ctx, `SELECT artist_id::text FROM artist_overrides WHERE redirect_artist_id=$1::uuid ORDER BY artist_id LIMIT 10001`, source.ID)
	if err != nil {
		return artistMergeScope{}, err
	}
	redirects := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return artistMergeScope{}, err
		}
		redirects = append(redirects, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return artistMergeScope{}, err
	}
	if len(redirects) > maxArtistOverrides {
		return artistMergeScope{}, artistScopeTooLarge()
	}
	if len(redirects) > 0 {
		more, err := loadArtistIdentities(ctx, tx, redirects)
		if err != nil {
			return artistMergeScope{}, err
		}
		for _, id := range redirects {
			before.Artists = append(before.Artists, more[id])
		}
	}
	releases, _, err := affectedArtistReleases(ctx, tx, []string{target.ID, source.ID})
	if err != nil {
		return artistMergeScope{}, err
	}
	sourceReleases, sourceTracks, err := affectedArtistReleases(ctx, tx, []string{source.ID})
	if err != nil {
		return artistMergeScope{}, err
	}
	if err := boundedArtistState(before); err != nil {
		return artistMergeScope{}, err
	}
	return artistMergeScope{before: before, redirects: redirects, releases: releases, sourceReleases: sourceReleases, nameCount: len(nameKeys), sourceTracks: sourceTracks}, nil
}

func (g *ArtistGovernance) mergeLocked(ctx context.Context, tx *sql.Tx, operationID string, target, source artistIdentity) (operations.Outcome, error) {
	scope, err := planArtistMerge(ctx, tx, target, source)
	if err != nil {
		return operations.Outcome{}, err
	}
	// 路由只在来源方变化，保留方自己的署名行不变。
	releases := scope.sourceReleases
	widen, err := mergeChangesProtectedNames(ctx, tx, target.ID, source.ID)
	if err != nil {
		return operations.Outcome{}, err
	}
	if widen {
		releases = scope.releases
	}
	before := scope.before
	keys := make([]string, 0, len(before.Bindings))
	for _, b := range before.Bindings {
		keys = append(keys, b.KeyID)
	}
	if len(keys) > 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO artist_name_bindings(key_id,artist_id,operation_id)
   SELECT unnest($1::text[]::uuid[]),$2::uuid,$3::uuid ON CONFLICT(key_id) DO UPDATE SET artist_id=EXCLUDED.artist_id,operation_id=EXCLUDED.operation_id`, keys, target.ID, operationID)
		if err != nil {
			return operations.Outcome{}, err
		}
	}
	oldIDs := append([]string{source.ID}, scope.redirects...)
	if _, err = tx.ExecContext(ctx, `UPDATE artist_assignment_overrides SET artist_id=$1::uuid,operation_id=$2::uuid WHERE artist_id=ANY($3::text[]::uuid[])`, target.ID, operationID, oldIDs); err != nil {
		return operations.Outcome{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO artist_overrides(artist_id,redirect_artist_id,redirect_operation_id)
   SELECT unnest($1::text[]::uuid[]),$2::uuid,$3::uuid ON CONFLICT(artist_id) DO UPDATE
   SET redirect_artist_id=EXCLUDED.redirect_artist_id,redirect_operation_id=EXCLUDED.redirect_operation_id`, oldIDs, target.ID, operationID); err != nil {
		return operations.Outcome{}, err
	}
	if err := incrementArtists(ctx, tx, []string{source.ID, target.ID}); err != nil {
		return operations.Outcome{}, err
	}
	mapping := map[string]string{}
	for _, id := range oldIDs {
		mapping[id] = target.ID
	}
	if err := g.refresh(ctx, tx, releases, append([]string{target.ID}, oldIDs...), mapping); err != nil {
		return operations.Outcome{}, err
	}
	after := emptyArtistState()
	updated, err := loadArtistIdentities(ctx, tx, append([]string{target.ID}, oldIDs...))
	if err != nil {
		return operations.Outcome{}, err
	}
	for _, a := range before.Artists {
		after.Artists = append(after.Artists, updated[a.ID])
	}
	for _, b := range before.Bindings {
		b.ArtistID = target.ID
		b.OperationID = &operationID
		after.Bindings = append(after.Bindings, b)
	}
	for _, a := range before.Assignments {
		a.ArtistID = target.ID
		a.OperationID = &operationID
		after.Assignments = append(after.Assignments, a)
	}
	after.Changes = map[string]any{"kind": operations.TypeArtistMerge, "source": artistNameSnapshot(source), "target": artistNameSnapshot(target), "name_count": scope.nameCount, "release_count": len(scope.sourceReleases), "track_count": scope.sourceTracks}
	if err := boundedArtistState(after); err != nil {
		return operations.Outcome{}, err
	}
	return operations.Outcome{TargetType: operations.TargetArtist, TargetID: target.ID, Targets: artistTargets(oldIDs...), ExpectedRevision: target.Revision, ResultRevision: target.Revision + 1, Before: before, After: after,
		Response: map[string]any{"operation_id": operationID, "artist_id": target.ID, "revision": target.Revision + 1, "source": map[string]any{"id": source.ID, "revision": source.Revision + 1, "redirect_artist_id": target.ID}}}, nil
}

func autoMergeTarget(ctx context.Context, tx *sql.Tx, a, b string) (string, error) {
	var target string
	err := tx.QueryRowContext(ctx, `SELECT a.id::text FROM artists a WHERE a.id IN ($1,$2)
 ORDER BY EXISTS(SELECT FROM artist_overrides o WHERE o.artist_id=a.id AND o.display_name IS NOT NULL) DESC,
 (SELECT count(*) FROM artist_effective_credits c WHERE c.artist_id=a.id) DESC,a.id LIMIT 1`, a, b).Scan(&target)
	return target, err
}

// CurationMergeExecutor 持目录锁确定保留的身份，再核对本次合并的外部证据。
func (g *ArtistGovernance) CurationMergeExecutor(a, b string, check func(context.Context, *sql.Tx) error) operations.Executor {
	return func(ctx context.Context, tx *sql.Tx, operationID string) (operations.Outcome, error) {
		if err := lockArtistCatalog(ctx, tx); err != nil {
			return operations.Outcome{}, err
		}
		if a == b {
			return operations.Outcome{}, operations.Conflict("same_artist", i18n.T("不能合并同一位艺人。", "You can't merge an artist with themselves."))
		}
		ids, err := lockArtists(ctx, tx, a, b)
		if err != nil {
			return operations.Outcome{}, err
		}
		if ids[a].RedirectArtistID != nil || ids[b].RedirectArtistID != nil {
			return operations.Outcome{}, operations.Conflict("artist_redirected", i18n.T("艺人已合并。请刷新后重试。", "This artist has been merged. Refresh the page and try again."))
		}
		target, err := autoMergeTarget(ctx, tx, a, b)
		if err != nil {
			return operations.Outcome{}, err
		}
		source := a
		if target == a {
			source = b
		}
		if err := check(ctx, tx); err != nil {
			return operations.Outcome{}, err
		}
		return g.mergeLocked(ctx, tx, operationID, ids[target], ids[source])
	}
}
