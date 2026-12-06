package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 问题的读取（阶段 M4 第二项，只有管理员）：问题列表按版本列出各类待处理与已核对的数目，版本的问题逐条给出原因、依据与核对状态。
// 列表、详情与“需要关注”使用相同的关注项投影。核对时传回问题的依据令牌。

const (
	// maxIssueSiblings 是归组冲突详情里同一目录其他版本的上限。
	maxIssueSiblings = 20
	// maxIssueMissingTracks 是缺失曲目详情的上限；依据令牌始终覆盖全部缺失曲目。
	maxIssueMissingTracks = 1000
)

// 问题列表的状态与类别筛选。
const (
	IssueStatusOpen     = apicontract.IssueStatusOpen
	IssueStatusReviewed = apicontract.IssueStatusReviewed

	IssueCategoryFields            = apicontract.IssueCategoryFields
	IssueCategoryUncertain         = apicontract.IssueCategoryUncertain
	IssueCategoryModelRejected     = apicontract.IssueCategoryModelRejected
	IssueCategoryModelUnverified   = apicontract.IssueCategoryModelUnverified
	IssueCategoryPluginUnverified  = apicontract.IssueCategoryPluginUnverified
	IssueCategoryUnidentified      = apicontract.IssueCategoryUnidentified
	IssueCategoryArtworkUnselected = apicontract.IssueCategoryArtworkUnselected
	IssueCategoryArtworkMissing    = apicontract.IssueCategoryArtworkMissing
	IssueCategoryCorrectionShelved = apicontract.IssueCategoryCorrectionShelved
	IssueCategoryGrouping          = apicontract.IssueCategoryGrouping
	IssueCategoryMissingTracks     = apicontract.IssueCategoryMissingTracks
)

// IssueListParams 是问题列表的已校验参数：Status 是 open 或 reviewed，Category 为空表示全部类别，Page 与 PageSize 都大于 0。
type IssueListParams struct {
	Status, Category string
	Page, PageSize   int
}

// IssueCounts 是一个版本（或全库）各类问题的条目数。
type IssueCounts struct {
	Fields            int64 `json:"fields"`
	Uncertain         int64 `json:"uncertain"`
	ModelRejected     int64 `json:"model_rejected"`
	ModelUnverified   int64 `json:"model_unverified"`
	PluginUnverified  int64 `json:"plugin_unverified"`
	Unidentified      int64 `json:"unidentified"`
	ArtworkUnselected int64 `json:"artwork_unselected"`
	ArtworkMissing    int64 `json:"artwork_missing"`
	CorrectionShelved int64 `json:"correction_shelved"`
	Grouping          int64 `json:"grouping"`
	MissingTracks     int64 `json:"missing_tracks"`
}

// IssueListItem 是问题列表的一行：版本摘要（attention_count 等于 Open 中字段合计与各发行级问题、缺失曲目的条目数之和）、所在的组、版本说明，以及待处理与已核对的数目。
type IssueListItem struct {
	Issues   json.RawMessage        `json:"issues"`
	Release  catalog.ReleaseSummary `json:"release"`
	GroupID  string                 `json:"group_id"`
	Edition  *string                `json:"edition"`
	Open     IssueCounts            `json:"open"`
	Reviewed IssueCounts            `json:"reviewed"`
}

// IssueSummaryCounts 是筛选项上的数字：有某类问题的版本数（All 是有任意一类的版本数）。
type IssueSummaryCounts struct {
	All               int64 `json:"all"`
	Fields            int64 `json:"fields"`
	Uncertain         int64 `json:"uncertain"`
	ModelRejected     int64 `json:"model_rejected"`
	ModelUnverified   int64 `json:"model_unverified"`
	PluginUnverified  int64 `json:"plugin_unverified"`
	Unidentified      int64 `json:"unidentified"`
	ArtworkUnselected int64 `json:"artwork_unselected"`
	ArtworkMissing    int64 `json:"artwork_missing"`
	CorrectionShelved int64 `json:"correction_shelved"`
	Grouping          int64 `json:"grouping"`
	MissingTracks     int64 `json:"missing_tracks"`
}

// IssueSummary 是两种状态下的筛选项数字；它不随类别筛选与分页变化。
type IssueSummary struct {
	Processing int64              `json:"processing"`
	Open       IssueSummaryCounts `json:"open"`
	Reviewed   IssueSummaryCounts `json:"reviewed"`
}

// IssuePage 是一页问题列表、满足筛选的版本总数与筛选项数字；Items 永远非 nil。
type IssuePage struct {
	Items   []IssueListItem
	Total   int64
	Summary IssueSummary
}

var removedPluginName = i18n.T("已移除的插件", "Removed plugin")

func issuePluginSQL(nameParam string) string {
	return `jsonb_build_object('source',a.basis->>'source','external_id',a.basis->>'external_id',
 'source_name',coalesce((SELECT manifest->>'name' FROM source_plugins WHERE 'plugin:'||id=a.basis->>'source'), ` + nameParam + `::text))`
}

// issueCountsCTE 为每个可见版本按状态、类别和字段种类统计条目，列表、总数与筛选项数字都从它读。
const issueCountsCTE = `visible AS (` + catalog.VisibleReleaseIDsSQL + `), ` + visibleIssueCountsCTE

const visibleIssueCountsCTE = `issue_counts AS (
		SELECT releases.id,NOT state.ready AS processing, max(a.detected_at) FILTER (WHERE NOT a.reviewed) AS open_at,
        count(*) FILTER (WHERE a.kind IS NOT NULL AND NOT a.reviewed) AS open_all,
        count(*) FILTER (WHERE a.kind IN ('uncertain','model_external_mismatch','model_rejected','model_unverified','plugin_unverified') AND NOT a.reviewed) AS open_fields,
        count(*) FILTER (WHERE a.kind='uncertain' AND NOT a.reviewed) AS open_uncertain,
        count(*) FILTER (WHERE a.kind='model_rejected' AND NOT a.reviewed) AS open_model_rejected,
        count(*) FILTER (WHERE a.kind='model_unverified' AND NOT a.reviewed) AS open_model_unverified,
        count(*) FILTER (WHERE a.kind='plugin_unverified' AND NOT a.reviewed) AS open_plugin_unverified,
        count(*) FILTER (WHERE a.kind='unidentified' AND NOT a.reviewed) AS open_unidentified,
        count(*) FILTER (WHERE a.kind='artwork_unselected' AND NOT a.reviewed) AS open_artwork_unselected,
        count(*) FILTER (WHERE a.kind='artwork_missing' AND NOT a.reviewed) AS open_artwork_missing,
        count(*) FILTER (WHERE a.kind='correction_shelved' AND NOT a.reviewed) AS open_correction_shelved,
        count(*) FILTER (WHERE a.kind='grouping' AND NOT a.reviewed) AS open_grouping,
        count(*) FILTER (WHERE a.kind='missing' AND NOT a.reviewed) AS open_missing,
        count(*) FILTER (WHERE a.kind IS NOT NULL AND a.reviewed) AS reviewed_all,
        count(*) FILTER (WHERE a.kind IN ('uncertain','model_external_mismatch','model_rejected','model_unverified','plugin_unverified') AND a.reviewed) AS reviewed_fields,
        count(*) FILTER (WHERE a.kind='uncertain' AND a.reviewed) AS reviewed_uncertain,
        count(*) FILTER (WHERE a.kind='model_rejected' AND a.reviewed) AS reviewed_model_rejected,
        count(*) FILTER (WHERE a.kind='model_unverified' AND a.reviewed) AS reviewed_model_unverified,
        count(*) FILTER (WHERE a.kind='plugin_unverified' AND a.reviewed) AS reviewed_plugin_unverified,
        count(*) FILTER (WHERE a.kind='unidentified' AND a.reviewed) AS reviewed_unidentified,
        count(*) FILTER (WHERE a.kind='artwork_unselected' AND a.reviewed) AS reviewed_artwork_unselected,
        count(*) FILTER (WHERE a.kind='artwork_missing' AND a.reviewed) AS reviewed_artwork_missing,
        count(*) FILTER (WHERE a.kind='correction_shelved' AND a.reviewed) AS reviewed_correction_shelved,
        count(*) FILTER (WHERE a.kind='grouping' AND a.reviewed) AS reviewed_grouping,
        count(*) FILTER (WHERE a.kind='missing' AND a.reviewed) AS reviewed_missing
        FROM visible releases JOIN catalog_attention_release_state state ON state.release_id=releases.id
        LEFT JOIN catalog_attention_reviews a ON a.release_id=releases.id
        GROUP BY releases.id,state.ready
	)`

// issueFilter 返回状态与类别对应的条件（列来自 issue_counts）；参数已经校验过。
func issueFilter(status, category string) string {
	prefix := "open_"
	if status == IssueStatusReviewed {
		prefix = "reviewed_"
	}
	switch category {
	case IssueCategoryFields, IssueCategoryGrouping, IssueCategoryUncertain, IssueCategoryModelRejected, IssueCategoryModelUnverified, IssueCategoryPluginUnverified, IssueCategoryUnidentified, IssueCategoryArtworkUnselected, IssueCategoryArtworkMissing, IssueCategoryCorrectionShelved:
		return prefix + category + " > 0"
	case IssueCategoryMissingTracks:
		return prefix + "missing > 0"
	}
	return prefix + "all > 0"
}

// ListIssues 返回有问题的可见版本的一页，按有效标题、艺人与 ID 排序（与专辑列表一致）。查询执行失败时错误包含 ErrQuery。
func (s *Store) ListIssues(ctx context.Context, params IssueListParams) (IssuePage, error) {
	page := IssuePage{Items: []IssueListItem{}}
	summaryQuery := `WITH ` + issueCountsCTE + ` SELECT
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, "") + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryFields) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryUncertain) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryModelRejected) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryModelUnverified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryPluginUnverified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryUnidentified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryArtworkUnselected) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryArtworkMissing) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryCorrectionShelved) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryGrouping) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusOpen, IssueCategoryMissingTracks) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, "") + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryFields) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryUncertain) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryModelRejected) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryModelUnverified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryPluginUnverified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryUnidentified) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryArtworkUnselected) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryArtworkMissing) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryCorrectionShelved) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryGrouping) + `),
		COUNT(*) FILTER (WHERE ` + issueFilter(IssueStatusReviewed, IssueCategoryMissingTracks) + `), COUNT(*) FILTER (WHERE processing)
		FROM issue_counts`
	open, reviewed := &page.Summary.Open, &page.Summary.Reviewed
	if err := s.database.QueryRowContext(ctx, summaryQuery).Scan(&open.All, &open.Fields, &open.Uncertain, &open.ModelRejected, &open.ModelUnverified, &open.PluginUnverified, &open.Unidentified, &open.ArtworkUnselected, &open.ArtworkMissing, &open.CorrectionShelved, &open.Grouping, &open.MissingTracks,
		&reviewed.All, &reviewed.Fields, &reviewed.Uncertain, &reviewed.ModelRejected, &reviewed.ModelUnverified, &reviewed.PluginUnverified, &reviewed.Unidentified, &reviewed.ArtworkUnselected, &reviewed.ArtworkMissing, &reviewed.CorrectionShelved, &reviewed.Grouping, &reviewed.MissingTracks, &page.Summary.Processing); err != nil {
		return IssuePage{}, fmt.Errorf("%w: count issues: %w", catalog.ErrQuery, err)
	}
	counts := page.Summary.Open
	if params.Status == IssueStatusReviewed {
		counts = page.Summary.Reviewed
	}
	switch params.Category {
	case IssueCategoryFields:
		page.Total = counts.Fields
	case IssueCategoryUncertain:
		page.Total = counts.Uncertain
	case IssueCategoryModelRejected:
		page.Total = counts.ModelRejected
	case IssueCategoryModelUnverified:
		page.Total = counts.ModelUnverified
	case IssueCategoryPluginUnverified:
		page.Total = counts.PluginUnverified
	case IssueCategoryUnidentified:
		page.Total = counts.Unidentified
	case IssueCategoryArtworkUnselected:
		page.Total = counts.ArtworkUnselected
	case IssueCategoryArtworkMissing:
		page.Total = counts.ArtworkMissing
	case IssueCategoryCorrectionShelved:
		page.Total = counts.CorrectionShelved
	case IssueCategoryGrouping:
		page.Total = counts.Grouping
	case IssueCategoryMissingTracks:
		page.Total = counts.MissingTracks
	default:
		page.Total = counts.All
	}

	rows, err := s.database.QueryContext(ctx, `WITH `+issueCountsCTE+` SELECT `+releasesql.ReleaseSummaryProjection+`,
			releases.group_id::text,
          (SELECT coalesce(jsonb_agg(jsonb_build_object('kind',a.kind,'issue',a.issue,'field',a.field,
           'track_id',a.track_id,'reviewed',a.reviewed,'shown_value',coalesce(a.basis->'shown',a.basis->'value'),
           'candidates',a.basis->'candidates','reason',a.basis->'reason',
           'basis',CASE WHEN a.kind='missing' THEN jsonb_build_object('last_seen_at',to_timestamp((a.basis->>'seen_at')::numeric/1000000))
             ELSE a.basis-ARRAY['source_refs','layers','decisions','candidates','value','shown','reason'] END,
           'track_title',t.title) || CASE WHEN a.kind='plugin_unverified' THEN jsonb_build_object('plugin',`+issuePluginSQL("$5")+`) ELSE '{}'::jsonb END
           ORDER BY a.kind,a.field,a.track_id),'[]') FROM catalog_attention_reviews a LEFT JOIN track_effective t ON t.id=a.track_id
           WHERE a.release_id=releases.id AND a.reviewed=$3 AND ($4='' OR a.kind=$4 OR
           ($4='fields' AND a.kind IN ('uncertain','model_external_mismatch','model_rejected','model_unverified','plugin_unverified'))
           OR ($4='missing_tracks' AND a.kind='missing'))) AS issues,
            issue_counts.open_fields, issue_counts.open_uncertain, issue_counts.open_model_rejected, issue_counts.open_model_unverified, issue_counts.open_plugin_unverified,
			issue_counts.open_unidentified, issue_counts.open_artwork_unselected, issue_counts.open_artwork_missing, issue_counts.open_correction_shelved, issue_counts.open_grouping, issue_counts.open_missing,
			issue_counts.reviewed_fields, issue_counts.reviewed_uncertain, issue_counts.reviewed_model_rejected, issue_counts.reviewed_model_unverified, issue_counts.reviewed_plugin_unverified,
			issue_counts.reviewed_unidentified, issue_counts.reviewed_artwork_unselected, issue_counts.reviewed_artwork_missing, issue_counts.reviewed_correction_shelved, issue_counts.reviewed_grouping, issue_counts.reviewed_missing
		FROM issue_counts JOIN `+releasesql.ReleaseSource+` ON releases.id = issue_counts.id`+releasesql.ReleaseSummaryArtworkJoin+`
		WHERE `+issueFilter(params.Status, params.Category)+`
		ORDER BY LOWER(releases.title), LOWER(releases.artist), releases.id
		LIMIT $1 OFFSET $2`, params.PageSize, (params.Page-1)*params.PageSize, params.Status == IssueStatusReviewed, params.Category, removedPluginName.In(i18n.FromContext(ctx)))
	if err != nil {
		return IssuePage{}, fmt.Errorf("%w: list issues: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	for rows.Next() {
		var columns catalog.ReleaseSummaryColumns
		var item IssueListItem
		if err := rows.Scan(append(columns.ScanTargets(), &item.GroupID, &item.Issues,
			&item.Open.Fields, &item.Open.Uncertain, &item.Open.ModelRejected, &item.Open.ModelUnverified, &item.Open.PluginUnverified, &item.Open.Unidentified, &item.Open.ArtworkUnselected, &item.Open.ArtworkMissing, &item.Open.CorrectionShelved, &item.Open.Grouping, &item.Open.MissingTracks,
			&item.Reviewed.Fields, &item.Reviewed.Uncertain, &item.Reviewed.ModelRejected, &item.Reviewed.ModelUnverified, &item.Reviewed.PluginUnverified, &item.Reviewed.Unidentified, &item.Reviewed.ArtworkUnselected, &item.Reviewed.ArtworkMissing, &item.Reviewed.CorrectionShelved, &item.Reviewed.Grouping, &item.Reviewed.MissingTracks)...); err != nil {
			return IssuePage{}, err
		}
		if item.Release, err = columns.MetadataSummary(); err != nil {
			return IssuePage{}, err
		}
		item.Edition = item.Release.Edition
		page.Items = append(page.Items, item)
	}
	return page, rows.Err()
}

// IssueReviewInfo 是一条核对行的展示信息：设下它的操作、时间与核对人（用户名由传输层补上）。
type IssueReviewInfo struct {
	reason      *string
	By          json.RawMessage `json:"by"`
	OperationID string          `json:"operation_id"`
	ReviewedAt  time.Time       `json:"reviewed_at"`
	Reviewer    Reviewer        `json:"reviewer"`
}

// Reviewer 是核对人；Username 由传输层按 ID 批量补上（用户不存在时为空）。
type Reviewer struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// FieldIssue 给出字段问题的种类、对象及候选。Issue 与 Basis 一起标识本次核对。
type FieldIssue struct {
	Plugin               json.RawMessage  `json:"plugin,omitempty"`
	ShownValue           json.RawMessage  `json:"shown_value,omitempty"`
	Evidence             json.RawMessage  `json:"evidence,omitempty"`
	Kind                 string           `json:"kind"`
	TrackID              *string          `json:"track_id"`
	TrackTitle           *string          `json:"track_title"`
	Disc                 *int             `json:"disc"`
	Position             *int             `json:"position"`
	Issue                string           `json:"issue"`
	Field                string           `json:"field"`
	Value                *string          `json:"value"`
	ReasonCode           *string          `json:"reason_code"`
	Candidates           []string         `json:"candidates"`
	CandidateTrackCounts []int            `json:"candidate_track_counts"`
	Reviewable           bool             `json:"reviewable"`
	Basis                *string          `json:"basis"`
	Status               string           `json:"status"`
	Review               *IssueReviewInfo `json:"review"`
}

// IssueSibling 是同一扫描目录里的另一个可见版本。
type IssueSibling struct {
	ReleaseID string `json:"release_id"`
	GroupID   string `json:"group_id"`
	Title     string `json:"title"`
}

// GroupingIssue 是同一目录的归组冲突：原因码、涉及的来源相对路径、同一目录的其他版本，以及依据令牌与核对状态。
type GroupingIssue struct {
	ReasonCodes []string         `json:"reason_codes"`
	SourceRefs  []string         `json:"source_refs"`
	Truncated   bool             `json:"truncated"`
	Siblings    []IssueSibling   `json:"siblings"`
	Basis       string           `json:"basis"`
	Status      string           `json:"status"`
	Review      *IssueReviewInfo `json:"review"`
}

// MissingTrack 是一首缺失的曲目：碟与曲序、标题、来源相对路径、最后一次被看到的时间，以及它是否被仍然有效的核对覆盖。
type MissingTrack struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	MediumPosition int       `json:"medium_position"`
	Position       int       `json:"position"`
	Source         string    `json:"source"`
	LastSeenAt     time.Time `json:"last_seen_at"`
	Reviewed       bool      `json:"reviewed"`
}

// MissingTracksIssue 是缺失的曲目：总数、最多 maxIssueMissingTracks 首的明细，以及依据令牌与核对状态。
type MissingTracksIssue struct {
	Count     int64            `json:"count"`
	Tracks    []MissingTrack   `json:"tracks"`
	Truncated bool             `json:"truncated"`
	Basis     string           `json:"basis"`
	Status    string           `json:"status"`
	Review    *IssueReviewInfo `json:"review"`
}

// 核对状态与依据令牌随发行问题返回。
type ReleaseIssueReview struct {
	Basis  string           `json:"basis"`
	Status string           `json:"status"`
	Review *IssueReviewInfo `json:"review"`
}

type UnidentifiedIssue struct {
	ReleaseIssueReview
	Mode   string `json:"mode"`
	Method string `json:"method"`
}

type ShelvedScope struct {
	DirectoryKey string  `json:"directory_key"`
	LastError    *string `json:"last_error"`
	Attempts     int     `json:"attempts"`
	Model        *string `json:"model"`
}

type ArtworkUnselectedIssue struct {
	Reason *string `json:"reason"`
	ReleaseIssueReview
	Attachments json.RawMessage `json:"attachments"`
}

type ArtworkMissingIssue struct {
	Reason *string `json:"reason"`
	ReleaseIssueReview
	Links json.RawMessage `json:"links"`
}

type CorrectionShelvedIssue struct {
	ReleaseIssueReview
	Scopes []ShelvedScope `json:"scopes"`
}

// ReleaseIssues 是一个可见版本的全部问题。Release 是版本摘要（页面的标题与“需要关注”），Edition 是版本说明；
// Fields 永远非 nil；没有归组冲突或缺失曲目时对应一项为 null。
// 状态 open 表示还有待处理的部分；有核对行（Review 非空）而状态是 open，就是“核对之后情况变了”。
type ReleaseIssues struct {
	Unidentified      *UnidentifiedIssue      `json:"unidentified"`
	ArtworkUnselected *ArtworkUnselectedIssue `json:"artwork_unselected"`
	ArtworkMissing    *ArtworkMissingIssue    `json:"artwork_missing"`
	CorrectionShelved *CorrectionShelvedIssue `json:"correction_shelved"`
	ReleaseID         string                  `json:"release_id"`
	GroupID           string                  `json:"group_id"`
	Revision          int64                   `json:"revision"`
	Release           catalog.ReleaseSummary  `json:"release"`
	Edition           *string                 `json:"edition"`
	Fields            []FieldIssue            `json:"fields"`
	Grouping          *GroupingIssue          `json:"grouping"`
	MissingTracks     *MissingTracksIssue     `json:"missing_tracks"`
}

// ReviewerIDs 返回这些问题里全部核对人的 ID（可能重复），传输层用它批量补上用户名。
func (issues *ReleaseIssues) ReviewerIDs() []string {
	ids := []string{}
	for _, field := range issues.Fields {
		if field.Review != nil {
			ids = append(ids, field.Review.Reviewer.ID)
		}
	}
	if issues.Unidentified != nil && issues.Unidentified.Review != nil {
		ids = append(ids, issues.Unidentified.Review.Reviewer.ID)
	}
	if issues.ArtworkUnselected != nil && issues.ArtworkUnselected.Review != nil {
		ids = append(ids, issues.ArtworkUnselected.Review.Reviewer.ID)
	}
	if issues.ArtworkMissing != nil && issues.ArtworkMissing.Review != nil {
		ids = append(ids, issues.ArtworkMissing.Review.Reviewer.ID)
	}
	if issues.CorrectionShelved != nil && issues.CorrectionShelved.Review != nil {
		ids = append(ids, issues.CorrectionShelved.Review.Reviewer.ID)
	}
	if issues.Grouping != nil && issues.Grouping.Review != nil {
		ids = append(ids, issues.Grouping.Review.Reviewer.ID)
	}
	if issues.MissingTracks != nil && issues.MissingTracks.Review != nil {
		ids = append(ids, issues.MissingTracks.Review.Reviewer.ID)
	}
	return ids
}

// SetReviewerNames 按 ID 补上核对人的用户名（键是小写 UUID）。
func (issues *ReleaseIssues) SetReviewerNames(names map[string]string) {
	set := func(review *IssueReviewInfo) {
		if review != nil {
			review.Reviewer.Username = names[review.Reviewer.ID]
		}
	}
	for index := range issues.Fields {
		set(issues.Fields[index].Review)
	}
	if issues.Unidentified != nil {
		set(issues.Unidentified.Review)
	}
	if issues.ArtworkUnselected != nil {
		set(issues.ArtworkUnselected.Review)
	}
	if issues.ArtworkMissing != nil {
		set(issues.ArtworkMissing.Review)
	}
	if issues.CorrectionShelved != nil {
		set(issues.CorrectionShelved.Review)
	}
	if issues.Grouping != nil {
		set(issues.Grouping.Review)
	}
	if issues.MissingTracks != nil {
		set(issues.MissingTracks.Review)
	}
}

func issueStatus(open bool) string {
	if open {
		return IssueStatusOpen
	}
	return IssueStatusReviewed
}

// LoadReleaseIssues 读取一个可见版本的全部问题；不存在或不可见时返回 ErrReleaseNotFound。
func (s *Store) LoadReleaseIssues(ctx context.Context, releaseID string) (ReleaseIssues, error) {
	result := ReleaseIssues{ReleaseID: releaseID, Fields: []FieldIssue{}}
	var sourceRoot, directory sql.NullString
	var columns catalog.ReleaseSummaryColumns
	err := s.database.QueryRowContext(ctx, `SELECT `+releasesql.ReleaseSummaryProjection+`, releases.group_id::text, releases.edit_revision,
			releases.source_root_id::text, releases.relative_directory
		FROM `+releasesql.ReleaseSource+releasesql.ReleaseSummaryArtworkJoin+` WHERE releases.id=$1::uuid AND `+releasesql.ReleaseVisiblePredicate, releaseID).
		Scan(append(columns.ScanTargets(), &result.GroupID, &result.Revision, &sourceRoot, &directory)...)
	if errors.Is(err, sql.ErrNoRows) {
		return ReleaseIssues{}, catalog.ErrReleaseNotFound
	}
	if err != nil {
		return ReleaseIssues{}, fmt.Errorf("%w: load release: %w", catalog.ErrQuery, err)
	}
	if result.Release, err = columns.MetadataSummary(); err != nil {
		return ReleaseIssues{}, err
	}
	result.Edition = result.Release.Edition
	reviews, err := s.loadIssueReviews(ctx, releaseID)
	if err != nil {
		return ReleaseIssues{}, err
	}
	if err := s.loadFieldIssues(ctx, &result, reviews); err != nil {
		return ReleaseIssues{}, err
	}
	if err := s.loadCurationIssues(ctx, &result, reviews); err != nil {
		return ReleaseIssues{}, err
	}
	if err := s.loadGroupingIssue(ctx, &result, reviews, sourceRoot, directory); err != nil {
		return ReleaseIssues{}, err
	}
	if err := s.loadMissingTracksIssue(ctx, &result, reviews); err != nil {
		return ReleaseIssues{}, err
	}
	return result, nil
}

// 核对人数随字段与曲目数变化，一次读取操作的作者与时间。
func (s *Store) loadIssueReviews(ctx context.Context, releaseID string) (map[string]*IssueReviewInfo, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT r.issue,o.after_state->>'reason',o.id::text,o.created_at,o.actor_id::text, `+operations.HandledBySQL+`
      FROM release_issue_reviews r JOIN operations o ON o.id=r.operation_id WHERE r.release_id=$1`, releaseID)
	if err != nil {
		return nil, fmt.Errorf("%w: load reviews: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	reviews := map[string]*IssueReviewInfo{}
	for rows.Next() {
		var key string
		var review IssueReviewInfo
		if err := rows.Scan(&key, &review.reason, &review.OperationID, &review.ReviewedAt, &review.Reviewer.ID, &review.By); err != nil {
			return nil, err
		}
		reviews[key] = &review
	}
	return reviews, rows.Err()
}

func (s *Store) loadFieldIssues(ctx context.Context, result *ReleaseIssues, reviews map[string]*IssueReviewInfo) error {
	rows, err := s.database.QueryContext(ctx, `SELECT field,kind,track_id::text,t.title,coalesce(t.disc_number,m.position),t.position,issue,coalesce(basis->>'value',basis->>'shown',''),coalesce(basis->'shown',basis->'value'),
     coalesce(basis->>'reason',kind),coalesce((SELECT jsonb_agg(v #>> '{}' ORDER BY n)
        FROM jsonb_array_elements(nullif(basis->'candidates','null')) WITH ORDINALITY e(v,n)),'[]')::text,
     nullif(basis->'candidate_track_counts','null'),basis::text,reviewed,
 CASE WHEN kind='plugin_unverified' THEN `+issuePluginSQL("$2")+` END
     FROM catalog_attention_reviews a LEFT JOIN track_effective t ON t.id=a.track_id
     LEFT JOIN media m ON m.id=t.medium_id
     WHERE a.release_id=$1 AND kind IN ('uncertain','model_external_mismatch','model_rejected','model_unverified','plugin_unverified')
     ORDER BY track_id NULLS FIRST,field,kind`, result.ReleaseID, removedPluginName.In(i18n.FromContext(ctx)))
	if err != nil {
		return fmt.Errorf("%w: load field issues: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	for rows.Next() {
		var issue FieldIssue
		var value, reason, candidates, basis string
		var counts, shown, plugin []byte
		var reviewed bool
		if err := rows.Scan(&issue.Field, &issue.Kind, &issue.TrackID, &issue.TrackTitle, &issue.Disc, &issue.Position, &issue.Issue, &value, &shown, &reason, &candidates, &counts, &basis, &reviewed, &plugin); err != nil {
			return err
		}
		issue.Plugin = plugin
		issue.ShownValue = shown
		issue.Evidence = json.RawMessage(basis)
		if bounded := releasesql.BoundedDisplayString(value); bounded != "" {
			issue.Value = &bounded
		}
		if bounded := releasesql.BoundedDisplayString(reason); bounded != "" {
			issue.ReasonCode = &bounded
		}
		if issue.Candidates, _, err = releasesql.DecodeBoundedStringArray(candidates, releasesql.MaxEvidenceCandidates, false); err != nil {
			return err
		}
		if counts != nil {
			if err := json.Unmarshal(counts, &issue.CandidateTrackCounts); err != nil {
				return err
			}
			if len(issue.CandidateTrackCounts) != len(issue.Candidates) {
				issue.CandidateTrackCounts = nil
			}
		}
		issue.Reviewable = true
		issue.Status = issueStatus(!reviewed)
		token := issueBasisToken(basis)
		issue.Basis = &token
		issue.Review = reviews[issue.Issue]
		result.Fields = append(result.Fields, issue)
	}
	return rows.Err()
}

func (s *Store) loadCurationIssues(ctx context.Context, result *ReleaseIssues, reviews map[string]*IssueReviewInfo) error {
	rows, err := s.database.QueryContext(ctx, `SELECT issue,basis::text,reviewed FROM catalog_attention_reviews
        WHERE release_id=$1 AND kind IN ('unidentified','artwork_unselected','artwork_missing','correction_shelved')`, result.ReleaseID)
	if err != nil {
		return fmt.Errorf("%w: load curation issues: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, basis string
		var reviewed bool
		if err := rows.Scan(&key, &basis, &reviewed); err != nil {
			return err
		}
		review := ReleaseIssueReview{Basis: issueBasisToken(basis), Status: issueStatus(!reviewed), Review: reviews[key]}
		switch key {
		case IssueCategoryUnidentified:
			issue := UnidentifiedIssue{ReleaseIssueReview: review}
			if err := json.Unmarshal([]byte(basis), &issue); err != nil {
				return err
			}
			result.Unidentified = &issue
		case IssueCategoryArtworkUnselected:
			issue := ArtworkUnselectedIssue{ReleaseIssueReview: review}
			if review.Review != nil {
				issue.Reason = review.Review.reason
			}
			if err := json.Unmarshal([]byte(basis), &issue); err != nil {
				return err
			}
			result.ArtworkUnselected = &issue
		case IssueCategoryArtworkMissing:
			issue := ArtworkMissingIssue{ReleaseIssueReview: review}
			if review.Review != nil {
				issue.Reason = review.Review.reason
			}
			if err := json.Unmarshal([]byte(basis), &issue); err != nil {
				return err
			}
			result.ArtworkMissing = &issue
		case IssueCategoryCorrectionShelved:
			issue := CorrectionShelvedIssue{ReleaseIssueReview: review}
			if err := json.Unmarshal([]byte(basis), &issue); err != nil {
				return err
			}
			result.CorrectionShelved = &issue
		}
	}
	return rows.Err()
}

func (s *Store) loadGroupingIssue(ctx context.Context, result *ReleaseIssues, reviews map[string]*IssueReviewInfo, sourceRoot, directory sql.NullString) error {
	var reason, sourceRefs, basis string
	var reviewed bool
	err := s.database.QueryRowContext(ctx, `SELECT basis->>'reason',basis->>'source_refs',basis::text,reviewed
      FROM catalog_attention_reviews WHERE release_id=$1 AND kind='grouping'`, result.ReleaseID).Scan(&reason, &sourceRefs, &basis, &reviewed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: load grouping issue: %w", catalog.ErrQuery, err)
	}
	issue := GroupingIssue{Siblings: []IssueSibling{}, Basis: issueBasisToken(basis), Status: issueStatus(!reviewed), Review: reviews[IssueGrouping]}
	var truncated bool
	if issue.SourceRefs, truncated, err = releasesql.DecodeBoundedStringArray(sourceRefs, catalog.MaxEvidenceSourceRefs, true); err != nil {
		return err
	}
	issue.Truncated = truncated
	issue.ReasonCodes, truncated = releasesql.SplitBoundedReasonCodes(reason)
	issue.Truncated = issue.Truncated || truncated
	if sourceRoot.Valid && directory.Valid {
		rows, err := s.database.QueryContext(ctx, `SELECT releases.id::text, releases.group_id::text, releases.title FROM `+releasesql.ReleaseSource+`
			WHERE releases.source_root_id = $1::uuid AND releases.relative_directory = $2 AND releases.id <> $3::uuid AND `+releasesql.ReleaseVisiblePredicate+`
			ORDER BY LOWER(releases.title), LOWER(releases.artist), releases.id LIMIT $4`, sourceRoot.String, directory.String, result.ReleaseID, maxIssueSiblings+1)
		if err != nil {
			return fmt.Errorf("%w: load grouping siblings: %w", catalog.ErrQuery, err)
		}
		defer rows.Close()
		for rows.Next() {
			if len(issue.Siblings) == maxIssueSiblings {
				issue.Truncated = true
				break
			}
			var sibling IssueSibling
			if err := rows.Scan(&sibling.ReleaseID, &sibling.GroupID, &sibling.Title); err != nil {
				return err
			}
			issue.Siblings = append(issue.Siblings, sibling)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	result.Grouping = &issue
	return nil
}

func (s *Store) loadMissingTracksIssue(ctx context.Context, result *ReleaseIssues, reviews map[string]*IssueReviewInfo) error {
	basis, exists, err := loadIssueBasis(ctx, s.database, result.ReleaseID, IssueMissingTracks)
	if err != nil {
		return fmt.Errorf("%w: load missing tracks basis: %w", catalog.ErrQuery, err)
	}
	if !exists {
		return nil
	}
	issue := MissingTracksIssue{Tracks: []MissingTrack{}, Basis: issueBasisToken(basis), Review: reviews[IssueMissingTracks]}
	var open int64
	if err := s.database.QueryRowContext(ctx, `SELECT `+releasesql.ReleaseOpenMissingTracks+` FROM releases WHERE releases.id = $1::uuid`, result.ReleaseID).Scan(&open); err != nil {
		return fmt.Errorf("%w: count open missing tracks: %w", catalog.ErrQuery, err)
	}
	issue.Status = issueStatus(open > 0)
	rows, err := s.database.QueryContext(ctx, `SELECT t.id::text,t.title,m.position,t.position,t.relative_path,t.observed_at,a.reviewed,count(*) OVER ()
     FROM catalog_attention_reviews a JOIN tracks t ON t.id=a.track_id JOIN media m ON m.id=t.medium_id
     WHERE a.release_id=$1 AND a.kind='missing'
     ORDER BY m.position,coalesce(t.sort_position,t.position),t.id
     LIMIT $2`, result.ReleaseID, maxIssueMissingTracks)
	if err != nil {
		return fmt.Errorf("%w: load missing tracks: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	for rows.Next() {
		var track MissingTrack
		var path string
		if err := rows.Scan(&track.ID, &track.Title, &track.MediumPosition, &track.Position, &path, &track.LastSeenAt, &track.Reviewed, &issue.Count); err != nil {
			return err
		}
		if safe, ok := releasesql.SafeRelativeSourceRef(path); ok {
			track.Source = safe
		} else {
			track.Source = releasesql.SafeSourceLabel(path, i18n.FromContext(ctx))
		}
		track.Title = releasesql.BoundedDisplayString(track.Title)
		issue.Tracks = append(issue.Tracks, track)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	issue.Truncated = issue.Count > int64(len(issue.Tracks))
	result.MissingTracks = &issue
	return nil
}

// ParseIssueListStatus 与 ParseIssueListCategory 校验问题列表的筛选：状态缺省为 open，类别缺省为全部；非法值返回 false。
func ParseIssueListStatus(values []string) (string, bool) {
	switch {
	case len(values) == 0:
		return IssueStatusOpen, true
	case len(values) == 1 && slices.Contains(apicontract.IssueListStatuses(), values[0]):
		return values[0], true
	}
	return "", false
}

func ParseIssueListCategory(values []string) (string, bool) {
	switch {
	case len(values) == 0:
		return "", true
	case len(values) == 1 && slices.Contains(apicontract.IssueListCategories(), values[0]):
		return values[0], true
	}
	return "", false
}
