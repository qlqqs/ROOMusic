package catalog

import (
	"context"
	"database/sql"
	"fmt"
)

// SaveTrackEmbedding 按模型与输入快照保存结果，同一输入连续失败时递增次数。
func (s *Store) SaveTrackEmbedding(ctx context.Context, candidate TrackAnalysisCandidate, model string, tagsVersion int16, embedding, tags []byte, category string) error {
	writer, ok := s.database.(interface {
		ExecContext(context.Context, string, ...any) (sql.Result, error)
	})
	if !ok {
		return fmt.Errorf("save track embedding: database is not writable")
	}
	status := "done"
	if category != "" {
		status = "failed"
	}
	_, err := writer.ExecContext(ctx, `INSERT INTO track_embeddings AS e (
 track_id,model,content_fingerprint,source_size,source_modified_at,cue_index_frames,cue_end_frames,status,embedding,failure_category,tags_version,tags)
 VALUES ($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11,$12)
 ON CONFLICT(track_id) DO UPDATE SET model=EXCLUDED.model,
 content_fingerprint=EXCLUDED.content_fingerprint,source_size=EXCLUDED.source_size,source_modified_at=EXCLUDED.source_modified_at,
 cue_index_frames=EXCLUDED.cue_index_frames,cue_end_frames=EXCLUDED.cue_end_frames,status=EXCLUDED.status,
 embedding=EXCLUDED.embedding,tags_version=EXCLUDED.tags_version,tags=EXCLUDED.tags,failure_category=EXCLUDED.failure_category,
 attempts=CASE WHEN e.model=EXCLUDED.model AND `+analysisSnapshotSQL("e", "EXCLUDED")+`
 AND e.status='failed' AND EXCLUDED.status='failed' THEN e.attempts+1 ELSE 1 END, analyzed_at=NOW()`,
		candidate.TrackID, model, candidate.ContentFingerprint, candidate.SourceSize, candidate.SourceModifiedAt,
		candidate.CueIndexFrames, candidate.CueEndFrames, status, embedding, category, tagsVersion, tags)
	if err != nil {
		return fmt.Errorf("save track embedding: %w", err)
	}
	return nil
}
