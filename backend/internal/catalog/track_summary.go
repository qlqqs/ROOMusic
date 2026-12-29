package catalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/releasesql"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const maxSummaryTrackIDs = 1000

// TrackAudioFacts 是上次扫描留下的安全音频事实，不包含路径或文件身份。
type TrackAudioFacts struct {
	SourceKind string  `json:"source_kind"`
	Codec      *string `json:"codec"`
	BitDepth   *int    `json:"bit_depth"`
	SampleRate *int    `json:"sample_rate"`
	Channels   *int    `json:"channels"`
	Bitrate    *int    `json:"bitrate"`
}

// TrackSummary 保留缺失曲目的元数据，发行与组始终是读取时的当前位置。
type TrackSummary struct {
	TrackID           string `json:"track_id"`
	Title             string `json:"title"`
	Artist            string `json:"artist"`
	lyricsMatchArtist string
	ArtistRefs        []ArtistRef     `json:"artist_refs"`
	GroupID           string          `json:"group_id"`
	Present           bool            `json:"present"`
	DurationSeconds   *float64        `json:"duration_seconds"`
	Release           ReleaseSummary  `json:"release"`
	Source            TrackAudioFacts `json:"source"`
}

// 按 ID 读取曲目的归属、在场判定与音频事实只在这里定义，完整摘要和播放流的轻查询共用。
const (
	trackReadSource   = ` FROM track_effective t JOIN media m ON m.id=t.medium_id`
	trackPresentSQL   = `t.source_status='present'`
	trackAudioColumns = `t.source_kind, NULLIF(BTRIM(t.codec), '') AS codec, t.bit_depth, t.sample_rate, t.channels, t.bitrate`
)

// 曲目、去重发行及批量计数保持同一语句快照，每发行只计算一次摘要；不扩大目录列表或详情的可见性。
var loadTrackSummariesSQL = `WITH selected_tracks AS MATERIALIZED (
 SELECT t.id, t.title, t.artist, ` + trackPresentSQL + ` AS present, dd.duration_seconds,
 ` + trackAudioColumns + `, m.release_id` + trackReadSource + `
 LEFT JOIN track_display_durations dd ON dd.track_id=t.id
 WHERE t.id = ANY($1::text[]::uuid[])
), summary_release_ids AS MATERIALIZED (
 SELECT DISTINCT release_id AS id FROM selected_tracks
), ` + releasesql.SelectedTrackArtistRefsCTE + `, ` + releasesql.BatchSummaryCountsCTE + `, ` + releasesql.BatchSummaryArtistRefsCTE + `, summaries (` + releasesql.BatchSummaryColumns + `,group_id) AS MATERIALIZED (
 SELECT ` + releasesql.BatchSummaryProjection + `, releases.group_id::text
 FROM ` + releasesql.ReleaseSource + ` JOIN summary_release_ids ON summary_release_ids.id=releases.id` + releasesql.BatchSummaryJoins + `
)
SELECT t.id::text,t.title,t.artist,t.present,t.duration_seconds,
 t.source_kind,t.codec,t.bit_depth,t.sample_rate,t.channels,t.bitrate,
 s.id,s.title,s.album_title,s.group_title,s.edition,s.artist,s.album_artist,s.year,s.source_type,s.media_type,s.album_types,s.medium_count,s.track_count,s.attention_count,
 s.artwork_key,s.artwork_mime,s.artwork_width,s.artwork_height,s.artist_refs,s.album_artist_refs,s.group_id,COALESCE(track_artist_refs.artist_refs,'[]'::jsonb),` + releasesql.TrackArtistTagText + `
FROM selected_tracks t JOIN summaries s ON s.id=t.release_id::text
 LEFT JOIN track_artist_refs ON track_artist_refs.track_id=t.id`

// LoadTrackSummaries 批量读取含 missing 的曲目摘要；无效 UUID 跳过、小写去重，不存在者无键。
// 空输入不查库，不同有效 ID 最多 1,000 个；缺失曲目仍保留标题、艺人、发行及扫描事实。
func (s *Store) LoadTrackSummaries(ctx context.Context, trackIDs []string) (map[string]TrackSummary, error) {
	result := map[string]TrackSummary{}
	ids := make([]string, 0, min(len(trackIDs), maxSummaryTrackIDs))
	seen := map[string]bool{}
	for _, id := range trackIDs {
		if !uuid.Valid(id) {
			continue
		}
		id = strings.ToLower(id)
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		if len(ids) > maxSummaryTrackIDs {
			return nil, fmt.Errorf("load track summaries: more than %d tracks", maxSummaryTrackIDs)
		}
	}
	if len(ids) == 0 {
		return result, nil
	}
	rows, err := s.database.QueryContext(ctx, loadTrackSummariesSQL, ids)
	if err != nil {
		return nil, fmt.Errorf("load track summaries: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item TrackSummary
		var columns ReleaseSummaryColumns
		var refs []byte
		var tagText *string
		var duration sql.NullFloat64
		var audio trackAudioRow
		targets := []any{&item.TrackID, &item.Title, &item.Artist, &item.Present, &duration}
		targets = append(targets, audio.targets()...)
		targets = append(targets, columns.ScanTargets()...)
		targets = append(targets, &item.GroupID, &refs, &tagText)
		if err := rows.Scan(targets...); err != nil {
			return nil, fmt.Errorf("load track summaries: %w", err)
		}
		projection, err := readArtistProjection(refs)
		if err != nil {
			return nil, fmt.Errorf("load track summaries: %w", err)
		}
		item.ArtistRefs = projection.displayRefs()
		item.lyricsMatchArtist = projection.lyricsArtist(item.Artist)
		item.Artist = projection.displayText(item.Artist, tagText, item.ArtistRefs)
		item.Release, err = columns.Summary()
		if err != nil {
			return nil, fmt.Errorf("load track summaries: %w", err)
		}
		item.Source, err = audio.facts()
		if err != nil {
			return nil, fmt.Errorf("load track summaries: %w", err)
		}
		if duration.Valid && duration.Float64 > 0 && !math.IsNaN(duration.Float64) && !math.IsInf(duration.Float64, 0) {
			item.DurationSeconds = &duration.Float64
		}
		result[item.TrackID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load track summaries: %w", err)
	}
	return result, nil
}

const presentTrackAudioSQL = `SELECT ` + trackPresentSQL + `, ` + trackAudioColumns + trackReadSource + ` WHERE t.id=$1::uuid`

// PresentTrackAudio 只读一首在场曲目的音频事实，供播放流的每个分段请求使用；不存在或文件不在时返回 ErrTrackNotFound。
func (s *Store) PresentTrackAudio(ctx context.Context, trackID string) (TrackAudioFacts, error) {
	var present bool
	var audio trackAudioRow
	err := s.database.QueryRowContext(ctx, presentTrackAudioSQL, trackID).Scan(append([]any{&present}, audio.targets()...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return TrackAudioFacts{}, ErrTrackNotFound
	}
	if err != nil {
		return TrackAudioFacts{}, fmt.Errorf("%w: load track audio: %w", ErrQuery, err)
	}
	facts, err := audio.facts()
	if err != nil {
		return TrackAudioFacts{}, fmt.Errorf("load track audio: %w", err)
	}
	if !present {
		return TrackAudioFacts{}, ErrTrackNotFound
	}
	return facts, nil
}

// trackAudioRow 按 trackAudioColumns 的次序接收扫描事实。
type trackAudioRow struct {
	kind                           string
	codec                          sql.NullString
	depth, rate, channels, bitrate sql.NullInt64
}

func (r *trackAudioRow) targets() []any {
	return []any{&r.kind, &r.codec, &r.depth, &r.rate, &r.channels, &r.bitrate}
}

func (r *trackAudioRow) facts() (TrackAudioFacts, error) {
	if strings.TrimSpace(r.kind) == "" {
		return TrackAudioFacts{}, errors.New("empty source kind")
	}
	r.codec.String = strings.TrimSpace(r.codec.String)
	r.codec.Valid = r.codec.String != ""
	return TrackAudioFacts{SourceKind: r.kind, Codec: releasesql.StringPointerFromNull(r.codec),
		BitDepth: positiveAudioInt(r.depth), SampleRate: positiveAudioInt(r.rate),
		Channels: positiveAudioInt(r.channels), Bitrate: positiveAudioInt(r.bitrate)}, nil
}

func positiveAudioInt(value sql.NullInt64) *int {
	if !value.Valid || value.Int64 <= 0 {
		return nil
	}
	return releasesql.IntPointerFromNull(value)
}
