package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type snapshotBackfillRequest struct {
	Edition string
	Key     string
}

func snapshotRequest(s curation.WorkState) *snapshotBackfillRequest {
	var marker struct {
		Request *snapshotBackfillRequest `json:"snapshot_fields_request"`
	}
	if len(s.Result) > 0 {
		_ = json.Unmarshal(s.Result, &marker)
	}
	return marker.Request
}

func (w *Worker) backfillReleaseSnapshot(ctx context.Context, e catalog.CurationEvidence, s curation.WorkState, req snapshotBackfillRequest) error {
	status := "changed"
	var m MatchResult
	if e.ExternalID == req.Edition {
		if err := w.sources.Check(ctx, "musicbrainz"); err != nil {
			return err
		}
		var err error
		m, err = w.linkedTracks(ctx, e)
		switch {
		case errors.Is(err, sources.ErrNotFound):
			status = "unavailable"
		case err != nil:
			return sourceFailure(ctx, "musicbrainz", err)
		case m.Release == nil:
			return sources.ErrInvalidResponse
		default:
			status = "done"
		}
	}
	u := unit{w: w, subject: "release", id: e.ID, ruleVersion: s.RuleVersion, generation: s.Generation, fixedGeneration: true}
	// 取得详情在事务外，字段、快照引用和消费标记一起提交；重试沿用同一维护请求键。
	apply := func(batch string) error {
		return w.writer.MatchWrite(ctx, operations.Origin{Source: "curation"}, "", func(tx *sql.Tx, writer *curation.Writer) error {
			if err := writer.LockEditionReview(ctx, tx, e.ID); err != nil {
				return err
			}
			var snapshot string
			if status == "done" {
				p := matchWritePlan{evidence: e}
				if err := p.planSnapshot(ctx, tx, m); err != nil {
					return err
				}
				if p.snapshotID == "" {
					return sources.ErrInvalidResponse
				}
				snapshot = p.snapshotID
				source := curation.Source{MatchOperationID: e.MatchOperationID, BasisText: i18n.T("按已有 MusicBrainz 对应补全发行字段", "Release fields filled in from the existing MusicBrainz match")}
				write := func(_ context.Context, step string, fn func(string, string) error) error {
					err := fn(batch, u.key("snapshot_fields/"+req.Key+"/"+step))
					if failureCode(err) == "nothing_to_apply" {
						return nil
					}
					return err
				}
				if err := writeSnapshotFields(ctx, writer, p, curation.LinkRequest{Source: source}, write, func(string) {}); err != nil {
					return err
				}
				// 只推进取证时仍稳定的基线；文件或输入本已变化时由原队列继续复核。
				if s.Status == "matched" && s.InputDigest == ReleaseDigest(e) && (s.FileDigest == "" || s.FileDigest == e.FileDigest) {
					fresh, err := catalog.LoadCurationEvidence(ctx, tx, []string{e.ID}, w.writer.ArtworkExists)
					if err != nil {
						return err
					}
					d := releaseInputs(fresh[e.ID])
					if _, err = tx.ExecContext(ctx, `UPDATE curation_work_states SET input_digest=$2,identity_digest=$3,gap_digest=$4,file_digest=$5
                    WHERE subject='release' AND target_id=$1 AND generation=$6`, e.ID, d.full, d.identity, d.gap, d.file, s.Generation); err != nil {
						return err
					}
				}
				if _, err := tx.ExecContext(ctx, `UPDATE curation_release_match_results SET snapshot_id=$2 WHERE release_id=$1 AND source='musicbrainz' AND status='matched' AND (match_operation_id IS NULL OR match_operation_id=nullif($3,'')::uuid)`, e.ID, snapshot, e.MatchOperationID); err != nil {
					return err
				}
			}
			result, err := tx.ExecContext(ctx, `UPDATE curation_work_states SET result=(result-'snapshot_fields_request') ||
 jsonb_build_object('snapshot_fields_status',$5::text) || CASE WHEN $5='done' THEN jsonb_build_object('snapshot_fields',$4::text,'snapshot_fields_version',$7::integer,'track_fields','done') WHEN $5='unavailable' THEN jsonb_build_object('track_fields','unavailable') ELSE '{}'::jsonb END,
 updated_at=now() WHERE subject='release' AND target_id=$1 AND generation=$2 AND updated_at=$6 AND coalesce(result->'snapshot_fields_request'->>'key','')=$3
 AND ($5='changed' OR EXISTS(SELECT FROM external_links WHERE source='musicbrainz' AND object_type='release' AND object_id=$1 AND external_id=$4))`, e.ID, s.Generation, req.Key, req.Edition, status, s.UpdatedAt, curation.SnapshotFieldsVersion)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err == nil && n != 1 {
				return errReleaseChanged
			}
			return err
		})
	}
	if status != "done" {
		return apply("")
	}
	return u.writeInBatch(ctx, "snapshot_fields", func(batch, key string) error { return apply(batch) })
}
