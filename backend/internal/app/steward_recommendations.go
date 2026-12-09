package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/recommend"
	"github.com/qlqq/roomusic/backend/internal/similar"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const recID = `{"type":"string","minLength":36,"maxLength":36}`
const probabilitySchema = `{"type":"number","minimum":0,"maximum":1}`
const daySchema = `{"type":"integer","minimum":1,"maximum":3650}`
const starsSchema = `{"type":"integer","minimum":1,"maximum":5}`
const playsSchema = `{"type":"integer","minimum":0,"maximum":9007199254740991}`
const filterProperties = `"tags":{"type":"array","maxItems":6,"items":{"type":"object","additionalProperties":false,"required":["key"],"properties":{
 "key":{"type":"string","minLength":1},"min":` + probabilitySchema + `,"max":` + probabilitySchema + `},"description":"至少填写 min 或 max，包含边界。"}},
 "listening":{"type":"object","additionalProperties":false,"properties":{
 "play_count_min":` + playsSchema + `,"play_count_max":` + playsSchema + `,
 "played_within_days":` + daySchema + `,"not_played_within_days":` + daySchema + `,
 "favorite":{"type":"boolean"},"rating_min":` + starsSchema + `,"rating_max":` + starsSchema + `}},
 "exclude_track_ids":{"type":"array","maxItems":500,"items":` + recID + `}`
const seedsProperty = `"seeds":{"type":"array","minItems":1,"maxItems":10,"items":{"type":"object","additionalProperties":false,"required":["type","id"],"properties":{
 "type":{"type":"string","enum":["track","album","artist"]},"id":` + recID + `,"weight":{"type":"number","minimum":0,"description":"正数，省略时为 1。"}}}}`
const draftProperties = `"draft_id":` + recID + `,"title":{"type":"string","minLength":1,"maxLength":100},
 "track_ids":{"type":"array","minItems":1,"maxItems":200,"items":` + recID + `},"note":{"type":"string","maxLength":300}`

type recommendationArgs struct {
	recommend.TrackFilter
	Where          json.RawMessage `json:"where"`
	ExcludeArtists []string        `json:"exclude_artist_ids"`
	Seeds          []similar.Seed  `json:"seeds"`
	Sort           string          `json:"sort"`
	Count          int             `json:"count"`
	Limit          int             `json:"limit"`
	Threshold      float64         `json:"threshold"`
	DraftID        string          `json:"draft_id"`
	Title          string          `json:"title"`
	Note           string          `json:"note"`
	TrackIDs       []string        `json:"track_ids"`
}

func recommendationTools(db *sql.DB, s *recommend.Service, audio *playback.Service) []tool.Definition {
	filter := filterProperties + "," + catalogtools.TrackWhereProperty()
	available := func(context.Context, tool.Caller) bool { return s.SoundAvailable() }
	list := recommendationTool("list_sound_tags", "查看声音标签", "List sound tags", "先查看库内达到 threshold（默认 0.5）的声音标签和曲目数。把返回的完整 key 用在 find_tracks 或 similar_tracks 的 tags 条件中。分数范围 0 到 1，instrumental 越高越偏纯音乐，danceability 越高越适合跳舞。", `"threshold":`+probabilitySchema, "", func(ctx context.Context, _ tool.Caller, p recommendationArgs) (any, error) {
		return s.SoundTags(ctx, p.Threshold)
	})
	list.Available = available
	find := recommendationTool("find_tracks", "按条件筛选曲目", "Find tracks", "从库内代表发行版筛选曲目，只能从工具结果里选歌。声音条件先用 list_sound_tags 查键，where 沿用 search_library 的曲目语法。listening 只查本人，天数从现在往前算，not_played_within_days 包括从未播放。tag_score 按第一个标签分数排序，有标签时默认该排序，其余默认随机。返回 tracks 和限量前的 matched_count，scores 按输入标签顺序。limit 默认 50。", filter+`,
 "exclude_artist_ids":{"type":"array","maxItems":50,"items":`+recID+`},
 "sort":{"type":"string","enum":["tag_score","random","most_played","least_recently_played"]},"limit":{"type":"integer","minimum":1,"maximum":200}`, "", func(ctx context.Context, c tool.Caller, p recommendationArgs) (any, error) {
		if p.Sort == "tag_score" && len(p.Tags) == 0 {
			return nil, invalidRec("tag_score 排序需要 tags")
		}
		if p.Sort == "" {
			p.Sort = "random"
			if len(p.Tags) > 0 {
				p.Sort = "tag_score"
			}
		}
		read := catalogtools.RecommendationCandidates(p.Where, tool.RoleAdmin.Allows(c.User), p.ExcludeArtists)
		return s.FindTracks(ctx, c.User.ID, read, p.TrackFilter, p.Sort, p.Limit)
	})
	near := recommendationTool("similar_tracks", "查找相似曲目", "Find similar tracks", "先用 search_library 查到种子曲目、专辑组或艺人的 ID，再查声音相似的曲目。支持多个带权重的种子。先用 list_sound_tags 查键；tags、where、listening 同 find_tracks。只从结果里选歌。count 默认 30，matched_count 为抽样和配额前的候选数。", filter+","+seedsProperty+`,"count":{"type":"integer","minimum":1,"maximum":100}`, `"seeds"`, func(ctx context.Context, c tool.Caller, p recommendationArgs) (any, error) {
		var read recommend.CandidateIDs
		if len(p.Tags) > 0 || len(p.Where) > 0 || p.Listening != (recommend.ListeningFilter{}) {
			read = catalogtools.RecommendationCandidates(p.Where, tool.RoleAdmin.Allows(c.User), nil)
		}
		return s.SimilarTracks(ctx, c.User.ID, read, p.TrackFilter, p.Seeds, p.Count)
	})
	near.Available = available
	// 六项分数和多语言曲名会增加每首的 JSON 长度，给 200 首的只读结果预留空间。
	find.MaxOutputBytes, near.MaxOutputBytes = 512<<10, 512<<10
	playable := map[[2]string]bool{}
	if audio != nil {
		for _, f := range audio.RenderFormats() {
			playable[[2]string{f.SourceKind, f.Codec}] = true
		}
	}
	durations := func(ctx context.Context, ids []string) (map[string]float64, error) {
		return catalogtools.DraftDurations(ctx, db, ids, func(kind, codec string) bool { return playable[[2]string{kind, codec}] })
	}
	draft := recommendationTool("draft_playlist", "生成歌单草稿", "Draft playlist", "只用工具结果中的曲目 ID，给出有序的歌单草稿，供用户播放或保存。追问修改同一歌单时沿用同一个 draft_id，并传入完整的新曲序。省略 draft_id 时生成新草稿。工具只校验和汇总，不保存歌单。", draftProperties, `"title","track_ids"`, func(ctx context.Context, _ tool.Caller, p recommendationArgs) (any, error) {
		title := strings.TrimSpace(p.Title)
		if title == "" {
			return nil, invalidRec("草稿标题不能为空")
		}
		id, err := catalogtools.DraftID(p.DraftID)
		if err != nil {
			return nil, err
		}
		return recommend.DraftPlaylist(ctx, id, title, p.Note, p.TrackIDs, durations)
	})
	return []tool.Definition{list, find, near, draft}
}

func recommendationTool(name, label, en, description, properties, required string, run func(context.Context, tool.Caller, recommendationArgs) (any, error)) tool.Definition {
	return tool.Definition{Name: name, Label: label, LabelEn: en, MinRole: tool.RoleMember, Scope: tool.ScopeRead, Untrusted: true, Description: description,
		Input: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` + properties + `},"required":[` + required + `]}`), Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(ctx context.Context, c tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			p := recommendationArgs{Count: 30, Limit: 50, Threshold: 0.5}
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, invalidRec("工具参数格式无效")
			}
			if err := p.validate(); err != nil {
				return nil, err
			}
			result, err := run(ctx, c, p)
			if err != nil {
				return nil, recommendationError(err)
			}
			return json.Marshal(result)
		}}
}
func invalidRec(msg string) error { return &tool.Error{Code: tool.CodeInvalidInput, Message: msg} }

func (p *recommendationArgs) validate() error {
	for _, ids := range [][]string{p.Exclude, p.ExcludeArtists, p.TrackIDs} {
		for i := range ids {
			if err := catalogtools.NormalizeID(&ids[i]); err != nil {
				return err
			}
		}
	}
	for i, seed := range p.Seeds {
		if err := catalogtools.NormalizeID(&p.Seeds[i].ID); err != nil {
			return err
		}
		if seed.Weight != nil && *seed.Weight <= 0 {
			return invalidRec("种子权重必须大于 0")
		}
	}
	f := p.Listening
	if f.MinPlays != nil && f.MaxPlays != nil && *f.MinPlays > *f.MaxPlays {
		return invalidRec("播放次数下限不能大于上限")
	}
	if f.MinRating != nil && f.MaxRating != nil && *f.MinRating > *f.MaxRating {
		return invalidRec("评分下限不能大于上限")
	}
	return nil
}
func recommendationError(err error) error {
	var invalid *tool.Error
	var missing recommend.UnavailableTracks
	switch {
	case errors.As(err, &invalid):
		return invalid
	case errors.As(err, &missing):
		return &tool.Error{Code: tool.CodeTargetNotFound, Message: missing.Error(), MissingTargetIDs: missing}
	case errors.Is(err, similar.ErrNotFound):
		return &tool.Error{Code: tool.CodeTargetNotFound, Message: "种子目标不存在"}
	case errors.Is(err, similar.ErrPending):
		return &tool.Error{Code: "sonic_pending", Message: "种子还在分析"}
	case errors.Is(err, similar.ErrUnavailable):
		return &tool.Error{Code: "sonic_unavailable", Message: "声音分析不可用"}
	case errors.Is(err, similar.ErrTagCondition):
		return invalidRec(err.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	default:
		return &tool.Error{Code: "database_unavailable", Message: "暂时无法读取曲库"}
	}
}
