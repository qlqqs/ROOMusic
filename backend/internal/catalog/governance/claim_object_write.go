package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

type claimObjectCounts struct {
	TrackCorrections int `json:"track_corrections,omitempty"`
	Links            int `json:"links,omitempty"`
	Suppressions     int `json:"suppressions,omitempty"`
	MatchDismissals  int `json:"match_dismissals,omitempty"`
}

func (c *claimObjectCounts) add(kind string) {
	switch kind {
	case ClaimKindTrackCorrection:
		c.TrackCorrections++
	case ClaimKindExternalLink:
		c.Links++
	case ClaimKindSuppression:
		c.Suppressions++
	case ClaimKindMatchDismissal:
		c.MatchDismissals++
	}
}

func (s claimSnapshot) trackRevisions(plan claimPlan) map[string]int64 {
	revisions := map[string]int64{}
	for _, item := range plan.Items {
		for _, id := range []string{item.Track, item.ToTrack} {
			if info, exists := s.Tracks[id]; exists {
				revisions[id] = info.Revision
			}
		}
	}
	return revisions
}

func nextClaimTrackRevisions(current map[string]int64) map[string]int64 {
	next := maps.Clone(current)
	for id := range next {
		next[id]++
	}
	return next
}

// 缺行和版本不一致均为冲突。执行和撤销在锁完组之后检查，操作记录展示复用只读检查。
func checkClaimTracks(ctx context.Context, q operations.Queryer, revisions map[string]int64, lock bool) (bool, error) {
	if len(revisions) == 0 {
		return true, nil
	}
	query := `SELECT id,edit_revision FROM tracks WHERE id=ANY($1::uuid[]) ORDER BY id`
	if lock {
		query += " FOR UPDATE"
	}
	rows, err := q.QueryContext(ctx, query, slices.Collect(maps.Keys(revisions)))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	count := 0
	match := true
	for rows.Next() {
		var id string
		var revision int64
		if err := rows.Scan(&id, &revision); err != nil {
			return false, err
		}
		if revisions[id] != revision {
			match = false
		}
		count++
	}
	return match && count == len(revisions), rows.Err()
}

func finishClaimChanges(ctx context.Context, tx *sql.Tx, state claimRecordState) error {
	tracks := slices.Sorted(maps.Keys(state.TrackRevisions))
	if len(tracks) > 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE tracks SET edit_revision=edit_revision+1 WHERE id=ANY($1::uuid[])`, tracks); err != nil {
			return err
		}
	}
	releases := []string{state.Source.ReleaseID, state.Target.ReleaseID}
	return projections.Refresh(ctx, tx, projections.Changes{Releases: releases, ArtistReleases: releases, SearchReleases: releases, SearchTracks: tracks})
}

func applyClaimObject(ctx context.Context, tx *sql.Tx, s claimSnapshot, item ClaimItem, operationID string, undo bool) error {
	target := s.Target.ReleaseID
	if item.ToTrack != "" {
		target = item.ToTrack
	}
	move := item.Action == ClaimActionMove
	switch item.Kind {
	case ClaimKindTrackCorrection:
		c := s.Source.TrackCorrections[item.row]
		field := LayerField{Target: "track", ID: c.Track, Field: c.Field, Layer: "manual"}
		original := LayerValue{Mode: c.Mode, Value: c.Value, OperationID: c.OperationID}
		if undo {
			if move {
				moved := field
				moved.ID = target
				if _, _, err := writeLayerValue(ctx, tx, LayerChange{LayerField: moved, UndoOwner: operationID}); err != nil {
					return err
				}
			}
			_, _, err := writeLayerValue(ctx, tx, LayerChange{LayerField: field, Next: &original, RestoreAbsent: true})
			return err
		}
		if move {
			moved := field
			moved.ID = target
			original.OperationID = operationID
			if _, _, err := writeLayerValue(ctx, tx, LayerChange{LayerField: moved, Next: &original, RestoreAbsent: true}); err != nil {
				return err
			}
		}
		_, _, err := writeLayerValue(ctx, tx, LayerChange{LayerField: field, UndoOwner: c.OperationID})
		return err
	case ClaimKindExternalLink:
		l := s.Source.Links[item.row]
		return transferClaimRow(ctx, tx, "external_links", "object_id", l.ID, l.ObjectID, target, l, move, undo)
	case ClaimKindSuppression:
		m := s.Source.Suppressions[item.row]
		return transferClaimRow(ctx, tx, "curation_suppressions", "target_id", m.ID, m.ObjectID, target, m, move, undo)
	}
	return nil
}

// 已迁移的行只改对象，保持编号与引用。跳过的行从来源清除，撤销按原始列写回。
func transferClaimRow(ctx context.Context, tx *sql.Tx, table, column, id, source, target string, row any, move, undo bool) error {
	data, err := json.Marshal(row)
	if err != nil {
		return err
	}
	// 外部对应可沿用原行编号改写；迁移和撤销都要核实仍是当时的行。
	sameValues := " AND (to_jsonb(stored)-'" + column + "')=(to_jsonb(jsonb_populate_record(NULL::" + table + ",$3::jsonb))-'" + column + "')"
	var result sql.Result
	switch {
	case move:
		if undo {
			source, target = target, source
		}
		result, err = tx.ExecContext(ctx, "UPDATE "+table+" stored SET "+column+"=$4 WHERE id=$1 AND "+column+"=$2"+sameValues, id, source, data, target)
	case undo:
		result, err = tx.ExecContext(ctx, "INSERT INTO "+table+" SELECT * FROM jsonb_populate_record(NULL::"+table+",$1::jsonb) ON CONFLICT DO NOTHING", data)
	default:
		result, err = tx.ExecContext(ctx, "DELETE FROM "+table+" stored WHERE id=$1 AND "+column+"=$2"+sameValues, id, source, data)
	}
	if err != nil {
		var dbError interface{ SQLState() string }
		if errors.As(err, &dbError) && dbError.SQLState() == "23505" {
			if undo {
				return errRevertConflict()
			}
			return errClaimChanged()
		}
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		if undo {
			return errRevertConflict()
		}
		return errClaimChanged()
	}
	return err
}

// 清除标记接口也按标记 UUID 升序取锁；内容标记与来源标记可成对清除。
func lockClaimSuppressions(ctx context.Context, tx *sql.Tx, items []ClaimItem, undo bool) error {
	ids := map[string]bool{}
	for _, item := range items {
		if item.Kind != ClaimKindSuppression {
			continue
		}
		if !undo || item.Action == ClaimActionMove {
			ids[item.identity] = true
		}
		if !undo && item.conflictID != "" {
			ids[item.conflictID] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	result, err := tx.ExecContext(ctx, `SELECT id FROM curation_suppressions WHERE id=ANY($1::uuid[]) ORDER BY id FOR UPDATE`, slices.Collect(maps.Keys(ids)))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != int64(len(ids)) {
		if undo {
			return errRevertConflict()
		}
		return errClaimChanged()
	}
	return nil
}
