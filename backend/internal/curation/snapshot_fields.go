package curation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// SnapshotFieldsVersion 区分旧版可能已按扫描依据作废的快照字段。
const SnapshotFieldsVersion = 1

// 调用者取得目录锁后，再核对原文、具体发行对应和本次匹配的文件依据。
func snapshotScanBasis(ctx context.Context, tx *sql.Tx, id, track string, r Request, fields map[string]catalog.CorrectionIntent) (map[string]json.RawMessage, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT jsonb_object_agg(field,scan_basis) FROM catalog_layer_values
 WHERE release_id=$1 AND track_id IS NOT DISTINCT FROM nullif($2,'')::uuid AND layer='scan'),'{}')
 FROM external_links l JOIN external_snapshots s ON s.entity_type='release' AND s.source=l.source AND s.entity_id=l.external_id
 WHERE l.source=$8 AND l.object_type='release' AND l.object_id=$1 AND s.id=$3 AND s.fetched_at=$7
 AND curation_release_file_digest(l.object_id)=$4 AND l.operation_id IS NOT DISTINCT FROM nullif($5,'')::uuid
 AND ($2='' OR EXISTS(SELECT FROM external_links t WHERE t.source=l.source AND t.object_type='track'
 AND t.object_id=nullif($2,'')::uuid AND t.external_id=$6)) FOR SHARE OF l,s`, id, track, r.Source.Snapshot.ID, r.Source.Snapshot.FileDigest, r.Source.MatchOperationID, r.recordingID, r.Source.Snapshot.FetchedAt, r.Source.Provider).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, operations.Conflict("item_stale", i18n.T("原记录对应的发行或曲目已变化。", "The release or track for the original record has changed."))
	}
	if err != nil {
		return nil, err
	}
	var basis map[string]json.RawMessage
	if err := json.Unmarshal(raw, &basis); err != nil {
		return nil, err
	}
	for name := range fields {
		if basis[name] == nil {
			basis[name] = json.RawMessage("null")
		}
	}
	return basis, nil
}

func (w *Writer) checkFieldWrite(ctx context.Context, tx *sql.Tx, spec operations.Spec, r Request, id string, revision int64) error {
	if w.artistReleaseTx != nil && w.artistReleaseTx == tx && w.artistReleaseID == id {
		// 艺人认定的外层事务已检查领取者和发行归属。
		return nil
	}
	return checkWrite(ctx, tx, spec, r.ConfirmedBy, id, r.ExpectedRevision, revision)
}
