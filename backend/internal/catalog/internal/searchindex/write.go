package searchindex

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

// RefreshRelease 与 RefreshTrack 只在调用方取得 CATP、写好事实后使用；不另开事务。
func RefreshRelease(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := refreshSubjects(ctx, tx, "release", []string{id}, nil)
	return err
}
func RefreshTrack(ctx context.Context, tx *sql.Tx, id string) error {
	return RefreshTracks(ctx, tx, []string{id})
}

// Apply 在锁内按块重读当前事实，返回实际写入的对象数；已完成的同代同 revision 绝不重复覆盖。ids 不能重复。
// release 任务只包含五个发行字段，曲目始终各有独立任务，不展开整个发行。
func Apply(ctx context.Context, tx *sql.Tx, s State, kind string, ids []string) (written int, err error) {
	if err = textnorm.LoadEmbedded(); err != nil {
		return 0, err
	}
	if !s.CurrentVersion() {
		return 0, ErrVersionMismatch
	}
	if kind != "release" && kind != "track" {
		return 0, errors.New("unknown projection subject")
	}
	for chunk := range slices.Chunk(ids, subjectRefreshChunk) {
		applied, err := applySubjectChunk(ctx, tx, s, kind, chunk)
		if err != nil {
			return 0, err
		}
		written += applied
	}
	return written, nil
}

func applySubjectChunk(ctx context.Context, tx *sql.Tx, s State, kind string, ids []string) (int, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO catalog_projection_subject_state(subject_kind,subject_id)
  SELECT $1,id FROM unnest($2::uuid[]) id ON CONFLICT DO NOTHING`, kind, ids); err != nil {
		return 0, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT subject_id::text,input_revision FROM catalog_projection_subject_state
  WHERE subject_kind=$1 AND subject_id=ANY($2::uuid[])
  AND (search_applied_generation<>$3 OR search_applied_input_revision<>input_revision)`, kind, ids, s.TargetGeneration)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var markers []subjectMarker
	var pending []string
	for rows.Next() {
		var m subjectMarker
		if err := rows.Scan(&m.ID, &m.Revision); err != nil {
			return 0, err
		}
		markers = append(markers, m)
		pending = append(pending, m.ID)
	}
	if err := rows.Err(); err != nil || len(pending) == 0 {
		return 0, err
	}
	return len(pending), writeSubjectChunk(ctx, tx, s, kind, pending, markers)
}

type value struct {
	Field      string   `json:"field"`
	Role       string   `json:"role"`
	Position   int      `json:"position"`
	Original   string   `json:"original"`
	Normalized string   `json:"normalized"`
	Grams      []string `json:"grams"`
	PunctuationValues
}
