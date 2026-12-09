package stewardtools

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/libraryfilter"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func RecommendationCandidates(where json.RawMessage, admin bool, excludeArtists []string) func(context.Context, *sql.Tx) ([]string, error) {
	return func(ctx context.Context, tx *sql.Tx) ([]string, error) {
		ids, err := libraryfilter.CandidateIDs(ctx, tx, where, admin, excludeArtists)
		var invalid *libraryfilter.Error
		if errors.As(err, &invalid) {
			return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: invalid.Message}
		}
		return ids, err
	}
}

// DraftDurations 只读取在场且根目录活动的来源，播放能力沿用本实例的渲染格式表。
func DraftDurations(ctx context.Context, db *sql.DB, ids []string, playable func(kind, codec string) bool) (map[string]float64, error) {
	return catalog.ReadWithLocalJITOff(ctx, db, func(tx *sql.Tx) (map[string]float64, error) {
		rows, err := tx.QueryContext(ctx, `SELECT t.id,t.source_kind,coalesce(t.codec,''),d.duration_seconds
 FROM tracks t JOIN library_roots r ON r.id=t.source_root_id AND r.status='active'
 LEFT JOIN track_display_durations d ON d.track_id=t.id AND d.duration_seconds>0 AND d.duration_seconds<'Infinity'::float8
 WHERE t.id=ANY($1::text[]::uuid[]) AND t.source_status='present'`, ids)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		durations := make(map[string]float64, len(ids))
		for rows.Next() {
			var id, kind, codec string
			var seconds sql.NullFloat64
			if err := rows.Scan(&id, &kind, &codec, &seconds); err != nil {
				return nil, err
			}
			if playable(kind, codec) {
				durations[id] = seconds.Float64
			}
		}
		return durations, rows.Err()
	})
}

// DraftID 首次提案时分配新标识；修改已有草稿时校验并规范化传入的标识。
func DraftID(id string) (string, error) {
	if id == "" {
		return uuid.New(), nil
	}
	err := NormalizeID(&id)
	return id, err
}
