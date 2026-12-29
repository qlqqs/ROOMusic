package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// 歌词的显示形态与来源：synced 的每行带开始时间，plain 的每行没有；source 区分内嵌标签与外置文件。
const (
	LyricsKindSynced     = metadata.LyricsKindSynced
	LyricsKindPlain      = metadata.LyricsKindPlain
	LyricsSourceEmbedded = metadata.LyricsSourceEmbedded
	LyricsSourceExternal = "external"
	LyricsSourceOnline   = "online"
)

type LyricsLine = metadata.LyricsLine
type Lyrics = metadata.Lyrics

// TrackLyrics 是歌词接口的响应：曲目没有可显示的歌词时 Lyrics 为 nil（JSON null）。
type TrackLyrics struct {
	TrackID string  `json:"track_id"`
	Lyrics  *Lyrics `json:"lyrics"`
}

// MatchTrackForLyrics 沿用曲目搜索的顺序，选出标题与艺人均精确匹配的第一首。
func (s *Store) MatchTrackForLyrics(ctx context.Context, artist, title string) (TrackSummary, error) {
	normalize := func(value string) string { return strings.ToLower(strings.Join(strings.Fields(value), " ")) }
	if textnorm.LoadEmbedded() == nil {
		normalize = textnorm.Text
	}
	artistKey, titleKey := normalize(artist), normalize(title)
	query := title
	if titleKey == "" {
		query = artist
	}
	return searchSnapshot(ctx, s, func(snapshot *Store, state CatalogState, generation int64) (TrackSummary, error) {
		plan := newSearchPlan(query, "tracks", state.SearchMode, generation)
		if plan.empty {
			return TrackSummary{}, ErrTrackNotFound
		}
		plan.artistAliases = state.ArtistsState == "ready"
		plan, err := snapshot.prepareSearchPlan(ctx, plan)
		if err != nil {
			return TrackSummary{}, err
		}
		first := func(plan searchPlan) (TrackSummary, error) {
			ids, err := snapshot.lyricsCandidates(ctx, plan, titleKey != "")
			if err != nil {
				return TrackSummary{}, err
			}
			return snapshot.firstLyricsMatch(ctx, ids, func(hit TrackSummary) bool {
				return (titleKey == "" || normalize(hit.Title) == titleKey) && (artistKey == "" || normalize(hit.lyricsMatchArtist) == artistKey)
			})
		}
		if plan.mode == "normalized" {
			hit, err := first(plan.exactTiers())
			// 标题键只在标点旁的空格上比搜索键宽。搜索键没有标点时，标题相同的曲目都在前两层，不必再查包含匹配。
			complete := titleKey != "" && !strings.ContainsFunc(plan.args[0].(string), unicode.IsPunct)
			if complete || !errors.Is(err, ErrTrackNotFound) {
				return hit, err
			}
		}
		return first(plan)
	})
}

// lyricsCandidates 按曲目搜索的顺序返回命中曲目。byTitle 时只留标题可能相同的：标题键相同的两个搜索键去掉空格后必然相同。
// 没有对上投影状态的曲目不筛，留给调用方按摘要比对。
func (s *Store) lyricsCandidates(ctx context.Context, plan searchPlan, byTitle bool) ([]string, error) {
	query := "WITH " + plan.hits + ", " + plan.entityHitsSQL() + `, matches AS (
 SELECT entity_id,min(match_rank) rank FROM entity_hits GROUP BY entity_id)
 SELECT m.entity_id::text FROM matches m `
	if plan.mode == "normalized" {
		query += `LEFT JOIN catalog_projection_subject_state s ON s.subject_kind='track'
 AND s.subject_id=m.entity_id AND s.search_applied_generation=$7`
		if byTitle {
			query += ` WHERE s.subject_id IS NULL OR replace(s.search_title,' ','')=replace($1,' ','')`
		}
		query += ` ORDER BY m.rank,coalesce(s.search_title,'') COLLATE "C",m.entity_id`
	} else {
		query += `JOIN track_effective t ON t.id=m.entity_id ORDER BY lower(t.title),lower(t.artist),t.id`
	}
	return s.artistIDs(ctx, plan.withArtistAliases(query), plan.args...)
}

// firstLyricsMatch 分批读取摘要，返回第一首符合的曲目。同名曲目可能有几千首，批次逐次加倍。
func (s *Store) firstLyricsMatch(ctx context.Context, ids []string, match func(TrackSummary) bool) (TrackSummary, error) {
	for size := 50; len(ids) > 0; size = min(2*size, maxSummaryTrackIDs) {
		batch := ids[:min(size, len(ids))]
		summaries, err := s.LoadTrackSummaries(ctx, batch)
		if err != nil {
			return TrackSummary{}, err
		}
		for _, id := range batch {
			hit, ok := summaries[id]
			if !ok || !hit.Present {
				return TrackSummary{}, fmt.Errorf("%w: missing lyrics candidate", ErrQuery)
			}
			if match(hit) {
				return hit, nil
			}
		}
		ids = ids[len(batch):]
	}
	return TrackSummary{}, ErrTrackNotFound
}

// LoadTrackLyrics 读取 present 曲目的歌词并解析；曲目不存在或已缺失时返回 ErrTrackNotFound。
// 它只读数据库，不触碰文件系统，也不检查目录状态（歌词是已入库的目录事实，停用目录后仍可浏览）。
// trackID 必须是 UUID 文本，由调用方在传输层校验。
func (s *Store) LoadTrackLyrics(ctx context.Context, trackID string) (TrackLyrics, error) {
	var id string
	var raw, layer sql.NullString
	var sidecar bool
	err := s.database.QueryRowContext(ctx, `SELECT t.id::text,f.value #>> '{}',f.layer,coalesce(t.lyrics_source='lrc_file',false)
 FROM tracks t LEFT JOIN catalog_field_layers f ON f.track_id=t.id AND f.field='lyrics' AND f.shown
 WHERE t.id=$1 AND t.source_status='present'`, trackID).Scan(&id, &raw, &layer, &sidecar)
	if errors.Is(err, sql.ErrNoRows) {
		return TrackLyrics{}, ErrTrackNotFound
	}
	if err != nil {
		return TrackLyrics{}, fmt.Errorf("load track lyrics: %w", err)
	}
	result := TrackLyrics{TrackID: id}
	if raw.Valid {
		if lyrics, ok := ParseLyrics(raw.String); ok {
			if layer.String == "external" {
				lyrics.Source = LyricsSourceOnline
			} else if layer.String == "scan" && sidecar {
				lyrics.Source = LyricsSourceExternal
			}
			result.Lyrics = &lyrics
		}
	}
	return result, nil
}

// ParseLyrics 按目录元数据的歌词规则生成显示行。
func ParseLyrics(raw string) (Lyrics, bool) {
	return metadata.ParseLyrics(raw)
}
