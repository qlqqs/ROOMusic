package governance

import (
	"context"
	"fmt"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

// maxClaimHints 是一个可见版本“可能接替了已不可见的《…》”的旧版本上限。
const maxClaimHints = 3

// ClaimHint 是专辑详情里“可能接替了已不可见的《…》”的一个旧版本。
type ClaimHint struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// LoadClaimHints 返回把可见版本 releaseID 列为推荐的待认领旧版本，最多 maxClaimHints 个，最近看到的在前；没有时是空切片。
// 命中条件与推荐一致，但不受推荐 5 个的上限限制：排在后面的版本也算“可能接替”。releaseID 不存在或不可见时返回 ErrReleaseNotFound。
func (s *Store) LoadClaimHints(ctx context.Context, releaseID string) ([]ClaimHint, error) {
	targets, err := s.claimHintTargets(ctx, []string{releaseID})
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, catalog.ErrReleaseNotFound
	}
	set, err := s.ClaimSet(ctx)
	if err != nil {
		return nil, err
	}
	hints, err := s.claimHints(ctx, set, targets)
	return hints[targets[0].id], err
}

// LoadClaimHintsBatch 为报告当前页批量读取实时认领提示；每个发行最多三条，不受正向推荐五条的限制。
// 最多接受一百个 ID，非法 ID 报错，重复项归一；不存在、不可见或没有提示的发行返回空切片。
// set 由调用方在开启事务之前从连接池的 Store 取得；s 读取与历史报告相同的只读 REPEATABLE READ 事务，命中项在其中复核。
// 调用方负责管理员权限。
func (s *Store) LoadClaimHintsBatch(ctx context.Context, set ClaimSet, releaseIDs []string) (map[string][]ClaimHint, error) {
	if len(releaseIDs) > 100 {
		return nil, fmt.Errorf("claim hints batch exceeds bound")
	}
	hints := make(map[string][]ClaimHint, len(releaseIDs))
	ids := make([]string, 0, len(releaseIDs))
	for _, id := range releaseIDs {
		if !uuid.Valid(id) {
			return nil, fmt.Errorf("invalid claim hint release ID")
		}
		id = strings.ToLower(id)
		if _, exists := hints[id]; exists {
			continue
		}
		ids = append(ids, id)
		hints[id] = []ClaimHint{}
	}
	if len(ids) == 0 {
		return hints, nil
	}
	targets, err := s.claimHintTargets(ctx, ids)
	if err != nil || len(targets) == 0 {
		return hints, err
	}
	found, err := s.claimHints(ctx, set, targets)
	if err != nil {
		return nil, err
	}
	for id, items := range found {
		hints[id] = items
	}
	return hints, nil
}

// claimHintTargets 返回 ids 里存在且可见的发行。
func (s *Store) claimHintTargets(ctx context.Context, ids []string) ([]claimPlace, error) {
	return readClaimPlaces(ctx, s.database, `NULL::timestamptz`, `releases.id=ANY($1::uuid[]) AND `+releasesql.ReleaseVisiblePredicate, ids)
}

// claimHints 为每个目标在集合里找同目录或同路径的旧版本，沿用集合的次序。
func (s *Store) claimHints(ctx context.Context, set ClaimSet, targets []claimPlace) (map[string][]ClaimHint, error) {
	hints := make(map[string][]ClaimHint, len(targets))
	for _, target := range targets {
		hints[target.id] = []ClaimHint{}
	}
	if len(set) == 0 {
		return hints, nil
	}
	samePath, err := s.claimPathMatches(ctx, set, targets)
	if err != nil {
		return nil, err
	}
	matched := make(map[string][]string, len(targets))
	var candidates []string
	for _, old := range set {
		hit := false
		for _, target := range targets {
			if old.sameDirectory(target) || samePath[claimMatch{old.id, target.id}] {
				matched[target.id] = append(matched[target.id], old.id)
				hit = true
			}
		}
		if hit {
			candidates = append(candidates, old.id)
		}
	}
	if len(candidates) == 0 {
		return hints, nil
	}
	titles, err := s.confirmClaims(ctx, candidates)
	if err != nil {
		return nil, err
	}
	for target, olds := range matched {
		for _, old := range olds {
			if title, ok := titles[old]; ok && len(hints[target]) < maxClaimHints {
				hints[target] = append(hints[target], ClaimHint{ID: old, Title: title})
			}
		}
	}
	return hints, nil
}

type claimMatch struct{ old, target string }

// claimPathMatches 找出路径集合与目标的 present 曲目有相同路径的旧版本。每条路径一次索引查找，走 tracks_bound_source_path_uq。
func (s *Store) claimPathMatches(ctx context.Context, set, targets []claimPlace) (map[claimMatch]bool, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT DISTINCT old.id::text,claim_medium.release_id::text
 FROM unnest($1::uuid[]) AS old(id) CROSS JOIN LATERAL `+claimPathSetFor("old.id")+` path_set
 JOIN tracks claim_track ON claim_track.source_root_id=path_set.root_id
  AND claim_track.relative_path=path_set.relative_path AND claim_track.source_identity IS NOT NULL
 JOIN media claim_medium ON claim_medium.id=claim_track.medium_id
 WHERE path_set.relative_path<>'' AND claim_medium.release_id=ANY($2::uuid[]) AND claim_track.source_status='present'`,
		claimPlaceIDs(set), claimPlaceIDs(targets))
	if err != nil {
		return nil, fmt.Errorf("%w: claim hints: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	matches := map[claimMatch]bool{}
	for rows.Next() {
		var match claimMatch
		if err := rows.Scan(&match.old, &match.target); err != nil {
			return nil, err
		}
		matches[match] = true
	}
	return matches, rows.Err()
}

func claimPlaceIDs(places []claimPlace) []string {
	ids := make([]string, len(places))
	for i, place := range places {
		ids[i] = place.id
	}
	return ids
}
