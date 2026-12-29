// Package stewardtools 将目录的公开读取能力适配为管家只读工具。
package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/libraryfilter"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const pageProperties = `"page":{"type":"integer","minimum":1,"maximum":1000000},"page_size":{"type":"integer","minimum":1,"maximum":50}`
const idProperty = `"id":{"type":"string","minLength":36,"maxLength":36}`
const queryProperty = `"q":{"type":"string","maxLength":200}`
const trackRoles = `"track_artist","lyricist","composer","arranger","conductor","performer","producer"`
const pageDescription = "page 从 1 开始，默认 1；page_size 默认 20、最大 50；根据 pagination 翻页。"

type input struct {
	Where         json.RawMessage `json:"where"`
	admin         bool
	ID            string  `json:"id"`
	RawQuery      *string `json:"q"`
	Query         string  `json:"-"`
	Type          string  `json:"type"`
	Page          int     `json:"page"`
	PageSize      int     `json:"page_size"`
	Attention     string  `json:"attention"`
	Sort          string  `json:"sort"`
	Role          string  `json:"role"`
	Initial       string  `json:"initial"`
	Participation string  `json:"participation"`
	Status        string  `json:"status"`
	Category      string  `json:"category"`
}

func definition(name, description string, role tool.Role, properties, required string, read func(context.Context, input) (any, error)) tool.Definition {
	return tool.Definition{
		Name: name, Description: description,
		Input: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` + properties + `},"required":[` + required + `]}`),
		// DTO 含 nullable 字段，当前 schema 子集不支持联合类型；输出复用业务 DTO 的对象合同。
		Output: json.RawMessage(`{"type":"object"}`), MinRole: role, Scope: tool.ScopeRead, Untrusted: true,
		Handler: func(ctx context.Context, caller tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			p := input{Page: 1, PageSize: 20, admin: tool.RoleAdmin.Allows(caller.User)}
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			if p.ID != "" {
				if err := NormalizeID(&p.ID); err != nil {
					return nil, err
				}
			}
			if p.RawQuery != nil {
				p.Query = *p.RawQuery
			} else if name == "search_library" && p.Where == nil {
				return nil, &tool.Error{Code: tool.CodeInvalidInput, Tool: name, Message: `$["q"]: 缺少必填属性`}
			}
			if strings.IndexFunc(p.Query, func(r rune) bool { return unicode.IsControl(r) && !unicode.IsSpace(r) }) >= 0 {
				return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "搜索词包含控制字符"}
			}
			p.Query = strings.TrimSpace(p.Query)
			if len(p.Query) > 200 {
				return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: "搜索词最多 200 字节"}
			}
			value, err := read(ctx, p)
			var filterErr *libraryfilter.Error
			if errors.As(err, &filterErr) {
				return nil, &tool.Error{Code: tool.CodeInvalidInput, Tool: name, Message: filterErr.Message}
			}
			if errors.Is(err, catalog.ErrReleaseNotFound) || errors.Is(err, catalog.ErrReleaseGroupNotFound) || errors.Is(err, catalog.ErrTrackNotFound) || errors.Is(err, catalog.ErrArtistNotFound) {
				return nil, &tool.Error{Code: tool.CodeTargetNotFound, Message: "目标不存在"}
			}
			if err != nil {
				return nil, err
			}
			return json.Marshal(value)
		},
	}
}

func pagination(p input, total int64) map[string]any {
	return map[string]any{"page": p.Page, "page_size": p.PageSize, "total": total}
}

// StewardTools 提供目录与元数据问题的只读工具；调用权限由工具注册表逐次检查。
func StewardTools(store *catalog.Store, issues *governance.Store) []tool.Definition {
	return []tool.Definition{
		definition("search_library", "按关键词搜索曲库时使用。q 是搜索词，type 为 albums、tracks 或 artists；返回对应摘要、命中依据与 pagination，total_relation=gte 表示总数是下界，应按 has_more 翻页。"+pageDescription+"type 为 albums 或 tracks 时可用 where 按字段筛选，写法同 list_albums；有 where 时 q 可省略。tracks 可用曲目字段和所在专辑的字段，结果按专辑、碟号、曲序排列，带 matched。artists 不支持 where。",
			tool.RoleMember, queryProperty+`,"type":{"type":"string","enum":["albums","tracks","artists"]},`+whereProperty(true)+","+pageProperties, `"type"`,
			func(ctx context.Context, p input) (any, error) {
				params := catalog.SearchParams{Query: p.Query, Type: p.Type, Page: p.Page, PageSize: p.PageSize}
				if p.Where != nil {
					return store.SearchFiltered(ctx, params, p.Where, p.admin)
				}
				return store.Search(ctx, params)
			}),
		definition("list_albums", `浏览专辑或查找待关注专辑时使用。返回专辑组摘要和代表版本；q 可筛选关键词，attention=required 只列待关注项，按标题排序。带 q 时 total_relation=gte 表示总数是下界，应按 has_more 翻页。where 按字段写条件筛专辑：{"all":[...]} 表示全部满足，{"any":[...]} 表示任一满足，组内可再嵌一层组；每个条件是 {field, op, value}，同一个版本同时满足才算命中，结果带 matched_release_id 和 matched（所用字段的当前值）。正则用 PostgreSQL 语法，区分大小写。整理字段（album.source.*、album.mb_match、album.latest_scan_added）仅管理员可用。`+pageDescription,
			tool.RoleMember, queryProperty+`,"attention":{"type":"string","enum":["required"]},`+whereProperty(false)+","+pageProperties, "",
			func(ctx context.Context, p input) (any, error) {
				params := catalog.ListParams{Search: p.Query, AttentionRequired: p.Attention == "required", Page: p.Page, PageSize: p.PageSize}
				if p.Where != nil {
					result, err := store.FilterReleaseGroups(ctx, params, p.Where, p.admin)
					return map[string]any{"items": result.Items, "pagination": catalog.ExactPagination(p.Page, p.PageSize, result.Total)}, err
				}
				result, err := store.ListReleaseGroups(ctx, params)
				return map[string]any{"items": result.Items, "pagination": result.SearchPagination}, err
			}),
		definition("get_album", "查看一张专辑的详情及版本时使用，id 是专辑组 UUID。返回专辑摘要、默认版本、releases 和代表版本的 field_layers；pagination 只对 releases 分页，服务层最多提供前 100 个版本，releases_truncated 标明是否超过此上限。"+pageDescription,
			tool.RoleMember, idProperty+","+pageProperties, `"id"`, detailReader(store, albumReader)),
		definition("get_release", "查看发行版本及曲目时使用，id 是版本 UUID。返回版本详情、署名、取值来历、media 和字段显示来源 field_layers；pagination 对所有介质的曲目统一分页，空介质不返回。不含歌词正文。"+pageDescription,
			tool.RoleMember, idProperty+","+pageProperties, `"id"`, detailReader(store, releaseReader)),
		definition("get_track", "查看单首曲目时使用，id 是曲目 UUID。返回安全曲目摘要、字段显示来源 field_layers 及 detail（曲序、音频事实、作品、署名和文件名）；缺失曲目的 detail 为 null。不读取歌词，不分页。",
			tool.RoleMember, idProperty, `"id"`, detailReader(store, trackReader)),
		definition("list_artists", "浏览艺人时使用。返回艺人摘要与参与专辑、曲目计数；可按 q、role、initial 筛选，initial 为 A–Z、kana 或 #；sort 默认为 name，也可为 album_count。"+pageDescription,
			tool.RoleMember, artistListProperties(), "",
			func(ctx context.Context, p input) (any, error) {
				if p.Sort == "" {
					p.Sort = "name"
				}
				return store.ListArtists(ctx, catalog.ArtistListParams{Query: p.Query, Role: p.Role, Initial: p.Initial, Sort: p.Sort, Page: p.Page, PageSize: p.PageSize})
			}),
		definition("get_artist", "查看艺人身份、名字与各角色参与数量时使用，id 是艺人 UUID。返回 artist、revision、name_source、names、names_pagination、role_counts 和 redirect_artist_id；名字固定返回服务层首批 20 条，本工具不分页。",
			tool.RoleMember, idProperty, `"id"`,
			func(ctx context.Context, p input) (any, error) { return store.LoadArtist(ctx, p.ID) }),
		definition("list_artist_albums", "查看艺人的专辑时使用，id 是艺人 UUID。默认只列专辑艺人关系，participation=any 列所有角色参与的专辑，q 筛选专辑标题；返回专辑组摘要及 credited_release_id。"+pageDescription,
			tool.RoleMember, idProperty+","+queryProperty+`,"participation":{"type":"string","enum":["any"]},`+pageProperties, `"id"`,
			func(ctx context.Context, p input) (any, error) {
				return store.ListArtistAlbums(ctx, p.ID, p.Page, p.PageSize, catalog.ArtistAlbumOptions{Participation: p.Participation, Query: p.Query})
			}),
		definition("list_artist_tracks", "按署名角色查看艺人的曲目时使用。id 为艺人 UUID；role 必填，可为 track_artist、lyricist、composer、arranger、conductor、performer、producer。返回安全曲目摘要，包含 present=false 的缺失曲目。"+pageDescription,
			tool.RoleMember, idProperty+`,"role":{"type":"string","enum":[`+trackRoles+`]},`+pageProperties, `"id","role"`,
			func(ctx context.Context, p input) (any, error) {
				return store.ListArtistTracks(ctx, p.ID, p.Role, p.Page, p.PageSize)
			}),
		definition("get_release_evidence", "管理员追溯版本标签值与整理来源时使用，id 为版本 UUID。返回字段的显示值、层与被覆盖的候选值，省略歌词、路径和引文。",
			tool.RoleAdmin, idProperty, `"id"`, evidenceReader(store)),
		definition("list_release_issues", "管理员查找待关注版本时使用。status 默认为 open，也可为 reviewed；category 可为 fields、uncertain、model_rejected、model_unverified、plugin_unverified、grouping、missing_tracks、unidentified、artwork_unselected、artwork_missing、correction_shelved，省略时列全部类别。返回版本摘要、问题计数、summary 与 pagination。"+pageDescription,
			tool.RoleAdmin, `"status":{"type":"string","enum":["open","reviewed"]},"category":{"type":"string","enum":["fields","uncertain","model_rejected","model_unverified","plugin_unverified","grouping","missing_tracks","unidentified","artwork_unselected","artwork_missing","correction_shelved"]},`+pageProperties, "",
			func(ctx context.Context, p input) (any, error) {
				if p.Status == "" {
					p.Status = governance.IssueStatusOpen
				}
				result, err := issues.ListIssues(ctx, governance.IssueListParams{Status: p.Status, Category: p.Category, Page: p.Page, PageSize: p.PageSize})
				if err != nil {
					return nil, err
				}
				for i := range result.Items {
					result.Items[i].Issues, err = issueData(result.Items[i].Issues, "field=lyrics&kind!=plugin_unverified", "*.basis.**.directory_key", "*.basis.**.directory_id")
					if err != nil {
						return nil, err
					}
				}
				return map[string]any{"items": result.Items, "summary": result.Summary, "pagination": pagination(p, result.Total)}, nil
			}),
		definition("get_release_issues", "管理员查看版本的字段、归组、缺失曲目、识别不了和修正搁置问题时使用，id 为版本 UUID。返回问题、依据令牌与核对状态，省略核对人身份；missing_tracks.pagination 对缺失曲目明细分页，原有 truncated 表示服务层明细上限。不对字段与归组分页。"+pageDescription,
			tool.RoleAdmin, idProperty+","+pageProperties, `"id"`, issueReader(issues)),
	}
}

func artistListProperties() string {
	initials := `"kana","#"`
	for c := 'A'; c <= 'Z'; c++ {
		initials += `,"` + string(c) + `"`
	}
	return queryProperty + `,"role":{"type":"string","enum":["release_artist","album_artist",` + trackRoles + `]},"initial":{"type":"string","enum":[` + initials + `]},"sort":{"type":"string","enum":["name","album_count"]},` + pageProperties
}

// NormalizeID 统一校验目录工具收到的 UUID，并转为查询和索引使用的小写形式。
func NormalizeID(id *string) error {
	if !uuid.Valid(*id) {
		return &tool.Error{Code: tool.CodeInvalidInput, Message: "标识必须是 UUID"}
	}
	*id = strings.ToLower(*id)
	return nil
}
