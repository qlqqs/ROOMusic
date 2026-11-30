package governance

import (
	"context"
	"fmt"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// 待认领依据旧发行留下的人工状态。推荐利用名下曲目路径和归组依据里的来源路径；
// 扫描把原有曲目改挂到新发行时，归组依据仍保留旧路径。

// maxClaimSuggestions 是详情里推荐的版本上限。
const maxClaimSuggestions = 5

// 推荐的理由码。
const (
	ClaimReasonSameFiles     = "same_files"
	ClaimReasonSameDirectory = "same_directory"
)

// ManualLinkWriterSQL 引用操作记录别名 w；认领和外部对应撤销共用同一人工来源判断。
const ManualLinkWriterSQL = `(w.id IS NOT NULL AND (
    (w.origin->>'source') IS DISTINCT FROM 'curation' OR coalesce(w.origin->>'confirmed_by','')<>''
    OR coalesce(w.origin->>'review_decision','')='human'))`

// 认领以发行和它现有的曲目为对象。下列投影共用于列表计数、判定和快照。
const claimTracksSQL = ` FROM tracks t JOIN media m ON m.id=t.medium_id WHERE m.release_id=releases.id`
const claimObjectsSQL = `(SELECT 'release' AS kind, releases.id UNION ALL SELECT 'track', t.id` + claimTracksSQL + `) claim_object`
const claimCorrectionsSQL = ` FROM track_corrections c WHERE c.track_id IN (SELECT t.id` + claimTracksSQL + `)`

// 按类型批量查找对象的对应。OFFSET 0 保留关联查找，避免按发行反复扫描整张表。
const claimLinkObjectsSQL = `(SELECT 'release' AS kind, ARRAY[releases.id] AS ids
    UNION ALL SELECT 'track', ARRAY(SELECT t.id` + claimTracksSQL + `)) claim_object`
const claimLinksSQL = ` FROM ` + claimLinkObjectsSQL + ` CROSS JOIN LATERAL (
    SELECT l.* FROM external_links l WHERE l.object_type=claim_object.kind AND l.object_id=ANY(claim_object.ids)
    OFFSET 0
) l LEFT JOIN operations w ON w.id=l.operation_id`
const claimSuppressionsSQL = ` FROM ` + claimObjectsSQL + ` JOIN curation_suppressions s
    ON s.target_type=claim_object.kind AND s.target_id=claim_object.id`

// releaseClaimablePredicate 在发行行存在、不可见（没有 present 曲目），并且至少留有一项人工状态时为真；引用外层的 releases。
// CASE 先排除可见发行与并入来源，再查人工状态。
// 组里“有别的发行”不看可见与否：扫描从不把新发行放进已有的组，所以组里有别的发行只可能来自人工归组，
// 而且同一张专辑的两个版本都被替换之后，先认领一个，另一个仍能认领回这张专辑。
const releaseClaimablePredicate = `(CASE WHEN NOT ` + releasesql.ReleaseVisiblePredicate + `
	AND NOT EXISTS (SELECT 1 FROM release_merges WHERE source_release_id = releases.id)
	THEN (
		EXISTS (SELECT 1 FROM release_corrections claim_correction WHERE claim_correction.release_id = releases.id)
		OR EXISTS (SELECT 1 FROM releases claim_sibling WHERE claim_sibling.group_id = releases.group_id AND claim_sibling.id <> releases.id)
		OR EXISTS (SELECT 1 FROM release_groups claim_default WHERE claim_default.default_release_id = releases.id)
		OR EXISTS (SELECT 1 FROM release_issue_reviews claim_review WHERE claim_review.release_id = releases.id)
		OR EXISTS (SELECT 1` + claimCorrectionsSQL + `)
		OR EXISTS (SELECT 1` + claimLinksSQL + ` WHERE ` + ManualLinkWriterSQL + `)
		OR EXISTS (SELECT 1` + claimSuppressionsSQL + `)
	) ELSE false END)`

// ClaimSuggestion 是一个推荐的新版本：可见版本的摘要与它所在的组（页面据此打开它的专辑）、版本说明、理由码与命中的路径数。
type ClaimSuggestion struct {
	Release catalog.ReleaseSummary `json:"release"`
	GroupID string                 `json:"group_id"`
	Edition *string                `json:"edition"`
	Reasons []string               `json:"reasons"`
	// SameFiles 是旧版本的路径集合里与这个版本的 present 曲目相同的路径数（没有命中 same_files 时为 0）。
	SameFiles int64 `json:"same_files"`
}

// claimPathSetFor 是旧版本 O 的路径集合：名下全部曲目的 (root, 相对路径)（原地替换后缺失的旧曲目仍保留路径），
// 再加上归组依据里 O 同一 root 的来源路径（最后一次被扫描时的文件清单，最多 100 条）。origin 是 O 的 ID 的 SQL 表达式；
// UNION 已去重。
func claimPathSetFor(origin string) string {
	return `(
	SELECT claim_track.source_root_id AS root_id, claim_track.relative_path
	FROM tracks claim_track
	JOIN media claim_medium ON claim_medium.id = claim_track.medium_id
	WHERE claim_medium.release_id = ` + origin + `
	UNION
	SELECT claim_origin.source_root_id, claim_ref.value
	FROM releases claim_origin
	JOIN release_grouping_evidence claim_evidence ON claim_evidence.release_id = claim_origin.id
	CROSS JOIN LATERAL jsonb_array_elements_text(
		CASE WHEN jsonb_typeof(claim_evidence.source_refs) = 'array' THEN claim_evidence.source_refs ELSE '[]'::jsonb END
	) AS claim_ref(value)
	WHERE claim_origin.id = ` + origin + ` AND claim_origin.source_root_id IS NOT NULL
)`
}

// LoadClaimSuggestions 返回旧版本 sourceID 的推荐版本，最多 maxClaimSuggestions 个，只含可见版本。
// 理由是下面任一条（可以同时命中）：same_files（路径集合里有路径与候选的某首 present 曲目相同，同一 root）；
// same_directory（同一 root、同一相对目录）。两个理由都命中的在前，然后按 same_files 命中的路径数、有效标题与 ID。
// 路径比较走 tracks_bound_source_path_uq（只含持有来源身份的曲目，扫描里 present 的曲目都持有），每条路径一次索引查找；
// 详情与列表只比较当前请求中的旧版本。
func (s *Store) LoadClaimSuggestions(ctx context.Context, sourceID string) ([]ClaimSuggestion, error) {
	sourceID = strings.ToLower(sourceID)
	items, err := s.claimSuggestions(ctx, []string{sourceID})
	return items[sourceID], err
}

func (s *Store) claimSuggestions(ctx context.Context, ids []string) (map[string][]ClaimSuggestion, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT old.id,candidate.* FROM unnest($1::uuid[]) AS old(id)
 CROSS JOIN LATERAL (
        WITH origin AS (
			SELECT id, source_root_id, relative_directory FROM releases WHERE id = old.id
		), path_set AS (SELECT root_id, relative_path FROM `+claimPathSetFor("old.id")+` WHERE relative_path <> ''),
		same_files AS (
			SELECT claim_medium.release_id AS release_id, COUNT(*) AS hits
			FROM path_set
			JOIN tracks claim_track ON claim_track.source_root_id = path_set.root_id
				AND claim_track.relative_path = path_set.relative_path AND claim_track.source_identity IS NOT NULL
			JOIN media claim_medium ON claim_medium.id = claim_track.medium_id
			WHERE claim_track.source_status = 'present'
			GROUP BY claim_medium.release_id
		), same_directory AS (
			SELECT releases.id AS release_id
			FROM origin JOIN `+releasesql.ReleaseSource+` ON releases.source_root_id = origin.source_root_id
				AND releases.relative_directory = origin.relative_directory
			WHERE origin.source_root_id IS NOT NULL AND origin.relative_directory IS NOT NULL
		)
		SELECT `+releasesql.ReleaseSummaryProjection+`, releases.group_id::text,
			COALESCE(same_files.hits, 0) AS hits, same_files.release_id IS NOT NULL AS by_files, same_directory.release_id IS NOT NULL AS by_directory
		FROM `+releasesql.ReleaseSource+releasesql.ReleaseSummaryArtworkJoin+`
		LEFT JOIN same_files ON same_files.release_id = releases.id
		LEFT JOIN same_directory ON same_directory.release_id = releases.id
		WHERE releases.id <> old.id AND `+releasesql.ReleaseVisiblePredicate+`
		  AND (same_files.release_id IS NOT NULL OR same_directory.release_id IS NOT NULL)
		ORDER BY (same_files.release_id IS NOT NULL AND same_directory.release_id IS NOT NULL) DESC,
			COALESCE(same_files.hits, 0) DESC, LOWER(releases.title), releases.id
		LIMIT $2) candidate ORDER BY old.id,(candidate.by_files AND candidate.by_directory) DESC, candidate.hits DESC,lower(candidate.title),candidate.id`, ids, maxClaimSuggestions)
	if err != nil {
		return nil, fmt.Errorf("%w: claim suggestions: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	suggestions := make(map[string][]ClaimSuggestion, len(ids))
	for _, id := range ids {
		suggestions[id] = []ClaimSuggestion{}
	}
	for rows.Next() {
		var columns catalog.ReleaseSummaryColumns
		var suggestion ClaimSuggestion
		var byFiles, byDirectory bool
		var sourceID string
		if err := rows.Scan(append(append([]any{&sourceID}, columns.ScanTargets()...), &suggestion.GroupID, &suggestion.SameFiles, &byFiles, &byDirectory)...); err != nil {
			return nil, err
		}
		if suggestion.Release, err = columns.Summary(); err != nil {
			return nil, err
		}
		suggestion.Edition = suggestion.Release.Edition
		suggestion.Reasons = []string{}
		if byFiles {
			suggestion.Reasons = append(suggestion.Reasons, ClaimReasonSameFiles)
		}
		if byDirectory {
			suggestion.Reasons = append(suggestion.Reasons, ClaimReasonSameDirectory)
		}
		suggestions[sourceID] = append(suggestions[sourceID], suggestion)
	}
	return suggestions, rows.Err()
}
