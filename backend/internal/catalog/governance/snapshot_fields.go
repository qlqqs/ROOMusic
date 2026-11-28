package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

// WithdrawSnapshotFields 只撤下以已失效对应为依据、且此刻仍由该操作持有的字段。
func WithdrawSnapshotFields(ctx context.Context, tx *sql.Tx, target, id, external string) error {
	var release string
	query := `SELECT 'release',a.release_id,a.field,a.operation_id FROM release_external_values a
 JOIN external_snapshots s ON s.id=a.snapshot_id WHERE a.release_id=$1 AND a.source='musicbrainz' AND s.entity_id=$2
 UNION ALL SELECT 'track',a.track_id,a.field,a.operation_id FROM media m JOIN tracks t ON t.medium_id=m.id
 JOIN track_external_values a ON a.track_id=t.id JOIN external_snapshots s ON s.id=a.snapshot_id
 WHERE m.release_id=$1 AND a.source='musicbrainz' AND s.entity_id=$2`
	args := []any{id, external}
	switch target {
	case "release":
		release = id
	case "track":
		if err := tx.QueryRowContext(ctx, `SELECT m.release_id FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=$1`, id).Scan(&release); err != nil {
			return err
		}
		query = `SELECT 'track',track_id,field,operation_id FROM track_external_values WHERE track_id=$1 AND source='musicbrainz' AND snapshot_id IS NOT NULL`
		args = []any{id}
	default:
		return nil
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	var changes []LayerChange
	for rows.Next() {
		c := LayerChange{LayerField: LayerField{Layer: "external", Source: "musicbrainz"}}
		if err := rows.Scan(&c.Target, &c.ID, &c.Field, &c.UndoOwner); err != nil {
			rows.Close()
			return err
		}
		changes = append(changes, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var tracks []string
	for _, c := range changes {
		if c.Target == "track" {
			tracks = append(tracks, c.ID)
		}
		if _, _, err := writeLayerValue(ctx, tx, c); err != nil {
			return err
		}
	}
	if len(changes) > 0 {
		ids := []string{release}
		slices.Sort(tracks)
		return projections.Refresh(ctx, tx, projections.Changes{Releases: ids, ArtistReleases: ids, SearchReleases: ids, SearchTracks: slices.Compact(tracks)})
	}
	return nil
}

// 扩展字段没有旧摘要列，操作记录直接取物化后的显示值。
func loadAdditionalEffective(ctx context.Context, q operations.Queryer, releaseID, trackID string, fields map[string]autoFieldState) ([]string, error) {
	defs := catalog.CorrectableFields
	if trackID != "" {
		defs = catalog.TrackCorrectableFields
	}
	var names []string
	for name, state := range fields {
		if _, ok := findCorrectionField(defs, name); !ok {
			state.Effective = nil
			fields[name] = state
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil, nil
	}
	slices.Sort(names)
	rows, err := q.QueryContext(ctx, `SELECT field,value FROM catalog_field_layers WHERE release_id=$1
 AND track_id IS NOT DISTINCT FROM nullif($2,'')::uuid AND field=ANY($3::text[]) AND shown`, releaseID, trackID, names)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var value json.RawMessage
		if err := rows.Scan(&name, &value); err != nil {
			return nil, err
		}
		state := fields[name]
		state.Effective = value
		fields[name] = state
	}
	return names, rows.Err()
}

func previewAdditionalFields(ctx context.Context, q operations.Queryer, record operations.Record, trackID string, fields map[string]autoFieldState, changes []operations.PreviewChange) ([]operations.PreviewChange, error) {
	names, err := loadAdditionalEffective(ctx, q, record.TargetID, trackID, fields)
	if err != nil {
		return nil, err
	}
	target, id := "release", record.TargetID
	if trackID != "" {
		target, id = "track", trackID
	}
	for _, name := range names {
		prior := fields[name]
		after, err := previewAutoField(ctx, q, target, id, name, record, prior, nil)
		if err != nil {
			return nil, err
		}
		changes = append(changes, operations.PreviewChange{Field: name, Before: prior.Effective, After: after})
	}
	return changes, nil
}
