package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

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
		const pageSize = 50
		for offset := 0; ; offset += pageSize {
			hits, more, err := snapshot.searchPage(ctx, plan, pageSize, offset)
			if err != nil {
				return TrackSummary{}, err
			}
			items, err := snapshot.completeSearch(ctx, "tracks", hits)
			if err != nil {
				return TrackSummary{}, err
			}
			for _, hit := range items.([]SearchTrackItem) {
				if (titleKey == "" || normalize(hit.Title) == titleKey) && (artistKey == "" || normalize(hit.lyricsMatchArtist) == artistKey) {
					return hit.TrackSummary, nil
				}
			}
			if !more {
				return TrackSummary{}, ErrTrackNotFound
			}
		}
	})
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
