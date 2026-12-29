package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
)

// 按组读取：把可见 Release 按 group_id 归拢，给出成员数、attention 之和与代表版本。组的可见性、搜索与 attention
// 语义都建立在 /releases 使用的同一批 SQL 常量之上，因此每组一个版本时，列表的总数、顺序与内容和 /releases 逐项对应。

// maxReleaseGroupMembers 是组详情返回的成员摘要上限；release_count 仍是完整数量。
const maxReleaseGroupMembers = 100

// ErrReleaseGroupNotFound 表示 ReleaseGroup 不存在，或它没有任何可见成员。
var ErrReleaseGroupNotFound = errors.New("release group not found")

const (
	// releaseGroupAttentionExpression 是组内全部可见成员的 attention 之和。子查询自己的 FROM 定义了 releases，
	// 常量里的 releases.* 都解析到子查询自己的行，而不是外层的代表版本。
	releaseGroupAttentionExpression = `(SELECT COALESCE(SUM(` + releasesql.ReleaseAttentionExpression + `), 0)::bigint
		FROM ` + releasesql.ReleaseSource + ` WHERE releases.group_id = ranked.group_id AND ` + releasesql.ReleaseVisiblePredicate + `)`
)

// releaseGroupAnyMemberMatchesSearch 在任一可见成员命中 /releases 的搜索条件时为真。
var releaseGroupAnyMemberMatchesSearch = `EXISTS (SELECT 1 FROM ` + releasesql.ReleaseSource + `
		WHERE releases.group_id = ranked.group_id AND ` + releasesql.ReleaseVisiblePredicate + ` AND ` + releaseSearchPredicate + `)`

// releaseGroupRankedCTE 为每个可见 Release 标出它在组内的名次（1 为代表版本）与组内可见成员数。onlyGroup 为真时只看
// 参数 $1 指定的组（详情）。
func releaseGroupRankedCTE(onlyGroup bool) string {
	groupFilter := ""
	if onlyGroup {
		groupFilter = " AND releases.group_id = $1::uuid"
	}
	return `ranked AS (
		SELECT releases.id, releases.group_id,
		       ROW_NUMBER() OVER (PARTITION BY releases.group_id ORDER BY ` + releasesql.ReleaseGroupMemberOrder + `) AS member_rank,
		       COUNT(*) OVER (PARTITION BY releases.group_id) AS release_count,
		       MIN(releases.created_at) OVER (PARTITION BY releases.group_id) AS added_at
		FROM ` + releasesql.ReleaseSource + `
		WHERE ` + releasesql.ReleaseVisiblePredicate + groupFilter + `
	)`
}

// ReleaseGroupPage 是一页组摘要和分页；Items 永远非 nil。带筛选词时总数有界。
type ReleaseGroupPage struct {
	Items []ReleaseGroupSummary
	SearchPagination
}

// listReleaseGroupsLegacy 供只看待关注的列表和未发布规范化搜索时的筛选使用，默认按代表版本的标题、艺人与 ID 排序，也支持加入时间倒序；
// 任一可见成员命中搜索、可见成员的 attention 之和大于 0 时组才命中对应的筛选。查询执行失败时错误包含 ErrQuery。
func (s *Store) listReleaseGroupsLegacy(ctx context.Context, params ListParams) (ReleaseGroupPage, error) {
	filters := ""
	queryArgs := []any{}
	if params.Search != "" {
		filters += " AND " + releaseGroupAnyMemberMatchesSearch
		queryArgs = append(queryArgs, escapeLikePattern(params.Search))
	}
	if params.AttentionRequired {
		filters += " AND " + releaseGroupAttentionExpression + " > 0"
	}

	// 首行携带总数，即使偏移越过末页也能返回；摘要只为页内代表版本生成。
	order := releaseGroupOrder(params.Sort)
	listQuery := "WITH " + releaseGroupRankedCTE(false) + `, selected AS MATERIALIZED (
 SELECT ranked.id,ranked.group_id,ranked.release_count,ranked.added_at FROM ranked WHERE ranked.member_rank=1` + filters + `
 ), page AS (
 SELECT ranked.*,row_number() OVER (ORDER BY ` + order + `) ord
 FROM selected ranked JOIN ` + releasesql.ReleaseSource + ` ON releases.id=ranked.id
 ORDER BY ` + order + " LIMIT $" + strconv.Itoa(len(queryArgs)+1) + " OFFSET $" + strconv.Itoa(len(queryArgs)+2) + `
 ), slots AS (
 SELECT count(*) total,0::bigint ord FROM selected UNION ALL SELECT NULL,ord FROM page)
 SELECT slots.total,detail.* FROM slots LEFT JOIN LATERAL (
 SELECT ` + releaseGroupSummaryProjection + ` FROM page ranked JOIN ` + releasesql.ReleaseSource + ` ON releases.id=ranked.id` + releasesql.ReleaseSummaryArtworkJoin + `
 WHERE ranked.ord=slots.ord OFFSET 0) detail ON true ORDER BY slots.ord`
	listArgs := append(queryArgs, params.PageSize, (params.Page-1)*params.PageSize)
	rows, err := s.database.QueryContext(ctx, listQuery, listArgs...)
	if err != nil {
		return ReleaseGroupPage{}, fmt.Errorf("%w: list release groups: %w", ErrQuery, err)
	}
	defer rows.Close()
	var total int64
	columns, err := rows.Columns()
	if err != nil {
		return ReleaseGroupPage{}, err
	}
	header := make([]any, len(columns))
	header[0] = &total
	for i := 1; i < len(header); i++ {
		header[i] = new(any)
	}
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return ReleaseGroupPage{}, err
		}
		return ReleaseGroupPage{}, fmt.Errorf("%w: missing group count", ErrQuery)
	}
	if err := rows.Scan(header...); err != nil {
		return ReleaseGroupPage{}, err
	}
	items := make([]ReleaseGroupSummary, 0, params.PageSize)
	for rows.Next() {
		item, scanErr := scanReleaseGroupSummary(rows, new(any))
		if scanErr != nil {
			return ReleaseGroupPage{}, scanErr
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return ReleaseGroupPage{}, err
	}
	// 这条语句为了排序本来就要选出全部命中组，下一页直接由精确总数得出；对外的总数仍与规范化搜索一样有界。
	result := ReleaseGroupPage{Items: items, SearchPagination: ExactPagination(params.Page, params.PageSize, total)}
	if params.Search != "" {
		result.Total, result.TotalRelation = boundedSearchTotal(total)
	}
	return result, nil
}

// LoadReleaseGroup 读取一个组的摘要、成员摘要（按代表版本规则排序，最多 maxReleaseGroupMembers 条）、人工修改版本号与生效中的
// 默认版本。组不存在或没有可见成员时返回 ErrReleaseGroupNotFound。
func (s *Store) LoadReleaseGroup(ctx context.Context, groupID string) (ReleaseGroupDetail, error) {
	summary, err := scanReleaseGroupSummary(s.database.QueryRowContext(ctx,
		"WITH "+releaseGroupRankedCTE(true)+" SELECT "+releaseGroupSummaryProjection+
			" FROM ranked JOIN "+releasesql.ReleaseSource+" ON releases.id = ranked.id"+releasesql.ReleaseSummaryArtworkJoin+
			" WHERE ranked.member_rank = 1",
		groupID))
	if errors.Is(err, sql.ErrNoRows) {
		return ReleaseGroupDetail{}, ErrReleaseGroupNotFound
	}
	if err != nil {
		return ReleaseGroupDetail{}, err
	}
	rows, err := s.database.QueryContext(ctx,
		"SELECT "+releasesql.ReleaseSummaryProjection+" FROM "+releasesql.ReleaseSource+releasesql.ReleaseSummaryArtworkJoin+
			" WHERE releases.group_id = $1::uuid AND "+releasesql.ReleaseVisiblePredicate+
			" ORDER BY "+releasesql.ReleaseGroupMemberOrder+" LIMIT $2",
		groupID, maxReleaseGroupMembers)
	if err != nil {
		return ReleaseGroupDetail{}, err
	}
	defer rows.Close()
	members := make([]ReleaseSummary, 0, maxReleaseGroupMembers)
	for rows.Next() {
		member, scanErr := scanReleaseSummary(rows)
		if scanErr != nil {
			return ReleaseGroupDetail{}, scanErr
		}
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return ReleaseGroupDetail{}, err
	}
	detail := ReleaseGroupDetail{ReleaseGroupSummary: summary, Releases: members}
	var stored sql.NullString
	if err := s.database.QueryRowContext(ctx, `SELECT edit_revision, default_release_id::text FROM release_groups WHERE id = $1::uuid`, groupID).
		Scan(&detail.Revision, &stored); err != nil {
		return ReleaseGroupDetail{}, err
	}
	// 已存的默认版本生效，当且仅当它是排在最前的可见成员：这与成员顺序用的是同一条规则，所以 default_release_id
	// 与 releases[0] 在同一份响应里总是一致的。
	if stored.Valid && len(members) > 0 && members[0].ID == stored.String {
		detail.DefaultReleaseID = &stored.String
	}
	return detail, nil
}

// releaseGroupSummaryProjection 是代表版本摘要，追加组 ID、可见成员数、attention 之和与最早可见加入时间。
var releaseGroupSummaryProjection = releasesql.ReleaseSummaryProjection + `,
		ranked.group_id::text,
		ranked.release_count,
		` + releaseGroupAttentionExpression + `, ranked.added_at`

func scanReleaseGroupSummary(row interface{ Scan(...any) error }, prefix ...any) (ReleaseGroupSummary, error) {
	var columns ReleaseSummaryColumns
	var group ReleaseGroupSummary
	if err := row.Scan(append(append(prefix, columns.ScanTargets()...), &group.ID, &group.ReleaseCount, &group.AttentionCount, &group.AddedAt)...); err != nil {
		return ReleaseGroupSummary{}, err
	}
	representative, err := columns.Summary()
	if err != nil {
		return ReleaseGroupSummary{}, err
	}
	group.AddedAt = group.AddedAt.UTC()
	group.Representative = representative
	return group, nil
}

type LibraryTotals struct {
	Total     int64 `json:"total"`
	Attention int64 `json:"attention"`
}

func (s *Store) LibraryTotals(ctx context.Context) (LibraryTotals, error) {
	var result LibraryTotals
	err := s.database.QueryRowContext(ctx, `SELECT count(*),count(*) FILTER(WHERE attention) FROM (
 SELECT releases.group_id,bool_or(EXISTS(SELECT FROM catalog_attention_reviews a WHERE a.release_id=releases.id AND NOT a.reviewed)) attention
 FROM releases WHERE `+releasesql.ReleaseVisiblePredicate+` GROUP BY releases.group_id) groups`).Scan(&result.Total, &result.Attention)
	return result, err
}
