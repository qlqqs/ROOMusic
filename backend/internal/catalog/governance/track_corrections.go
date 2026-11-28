package governance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"reflect"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/writegate"
	"github.com/qlqq/roomusic/backend/internal/operations"
)

const TypeTrackCorrection = "track_correction"

type TrackCorrectionState struct {
	TrackID   string            `json:"track_id"`
	ReleaseID string            `json:"release_id"`
	Revision  int64             `json:"revision"`
	Fields    []CorrectionField `json:"fields"`
}

type TrackCorrectionResult struct {
	TrackCorrectionState
	OperationID string `json:"operation_id"`
}

// 在同一条查询中读两个字段的版本、来源与有效值，避免并发修改产生混合状态。
func (s *Store) LoadTrackCorrectionState(ctx context.Context, trackID string) (TrackCorrectionState, error) {
	return s.loadTrackCorrectionState(ctx, trackID, true)
}

func (s *Store) loadTrackCorrectionState(ctx context.Context, trackID string, present bool) (TrackCorrectionState, error) {
	names := make([]string, len(catalog.EditableTrackFields))
	for i, f := range catalog.EditableTrackFields {
		names[i] = f.Name
	}
	rows, err := s.database.QueryContext(ctx, `SELECT t.id::text, m.release_id::text, t.edit_revision,
		f.field, scan.fields->f.field, COALESCE(obs.inferred,false), c.mode,c.value,
		a.mode,a.value,a.operation_id::text,o.origin->>'provider_kind',o.origin->>'provider',coalesce(a.writer_level,0),a.scan_basis,
		coalesce(NOT a.model AND NOT catalog_track_external_gap(t,f.field),false)
		FROM tracks t JOIN media m ON m.id=t.medium_id
		CROSS JOIN LATERAL (SELECT jsonb_build_object('title',t.title,'artist',t.artist,'track_number',t.position::text,
			'disc_number',m.position,'lyrics',nullif(t.lyrics,''),'duration_ms',
			CASE WHEN t.duration_seconds>0 AND t.duration_seconds<'Infinity'::float8 THEN round(t.duration_seconds*1000)::bigint END,
			'isrc',coalesce((SELECT jsonb_agg(value ORDER BY ordinal,value) FROM track_identifiers WHERE track_id=t.id AND kind='isrc'),
				CASE WHEN nullif(t.cue_isrc,'') IS NOT NULL THEN jsonb_build_array(t.cue_isrc) END),
			'works',CASE WHEN nullif(t.work_title,'') IS NOT NULL THEN jsonb_build_array(jsonb_build_object('title',t.work_title,'credits','[]'::jsonb)) END,
			'role_credits',(SELECT jsonb_agg(jsonb_build_object('role',role,'name',name) ORDER BY position,id) FROM track_credits WHERE track_id=t.id)) AS fields) scan
		CROSS JOIN unnest($3::text[]) WITH ORDINALITY AS f(field,position)
		LEFT JOIN track_observations obs ON obs.track_id=t.id AND obs.field_name=f.field
		LEFT JOIN track_corrections c ON c.track_id=t.id AND c.field=f.field
		LEFT JOIN catalog_track_automatic_fields a ON a.track_id=t.id AND a.field=f.field
		LEFT JOIN operations o ON o.id=a.operation_id
		WHERE t.id=$1::uuid AND (NOT $2 OR t.source_status='present') ORDER BY f.position`, trackID, present, names)
	if err != nil {
		return TrackCorrectionState{}, fmt.Errorf("%w: load track corrections: %w", catalog.ErrQuery, err)
	}
	defer rows.Close()
	var state TrackCorrectionState
	for rows.Next() {
		var f CorrectionField
		var corrected, automatic, operation, providerKind, provider sql.NullString
		var level catalog.AutoWriterLevel
		var basis []byte
		var hiddenByScan bool
		var scan, manualValue, autoValue []byte
		if err := rows.Scan(&state.TrackID, &state.ReleaseID, &state.Revision, &f.Field, &scan, &f.Uncertain,
			&corrected, &manualValue, &automatic, &autoValue, &operation, &providerKind, &provider, &level, &basis, &hiddenByScan); err != nil {
			return TrackCorrectionState{}, fmt.Errorf("%w: read track correction field: %w", catalog.ErrQuery, err)
		}
		if len(scan) > 0 {
			if err := json.Unmarshal(scan, &f.ScanValue); err != nil {
				return TrackCorrectionState{}, err
			}
		}
		if automatic.Valid {
			intent, err := catalog.DecodeManualIntent(f.Field, automatic.String, autoValue)
			if err != nil {
				return TrackCorrectionState{}, err
			}
			f.Auto = &catalog.AutoValue{Mode: intent.Mode, Value: intent.Value, OperationID: operation.String,
				ProviderKind: providerKind.String, Provider: provider.String, WriterLevel: level, ScanBasis: basis, HiddenByScan: hiddenByScan}
		}
		f.afterClear = f.ScanValue
		if f.Auto != nil && !f.Auto.HiddenByScan {
			f.afterClear = f.Auto.Value
		}
		f.EffectiveValue = f.ValueAfterClear()
		if corrected.Valid {
			intent, err := catalog.DecodeManualIntent(f.Field, corrected.String, manualValue)
			if err != nil {
				return TrackCorrectionState{}, err
			}
			f.Correction = &intent
			f.EffectiveValue = intent.Value
		}
		state.Fields = append(state.Fields, f)
	}
	if err := rows.Err(); err != nil {
		return TrackCorrectionState{}, fmt.Errorf("%w: read track corrections: %w", catalog.ErrQuery, err)
	}
	if len(state.Fields) == 0 {
		return TrackCorrectionState{}, catalog.ErrTrackNotFound
	}
	return state, nil
}

type TrackCorrectionRequest struct {
	TrackID          string
	ReleaseID        string // 按发行选曲的调用方可指定，写入前在锁内核对。
	ExpectedRevision int64
	Changes          map[string]CorrectionChange
}

func (r TrackCorrectionRequest) Fingerprint() string {
	changes := make(map[string]any, len(r.Changes))
	for name, change := range r.Changes {
		entry := map[string]any{"mode": change.Mode}
		if change.Mode == catalog.CorrectionSet {
			entry["value"] = change.SetValue(name)
		}
		changes[name] = entry
	}
	return operations.Fingerprint(map[string]any{"type": TypeTrackCorrection, "track_id": strings.ToLower(r.TrackID),
		"expected_revision": r.ExpectedRevision, "changes": changes})
}

// 锁序与扫描一致。曲目 present 同时保证所属发行可见。
func lockTrackCorrectionState(ctx context.Context, tx *sql.Tx, trackID string) (TrackCorrectionState, error) {
	if err := writegate.Lock(ctx, tx); err != nil {
		return TrackCorrectionState{}, err
	}
	var releaseID string
	err := tx.QueryRowContext(ctx, `SELECT r.id::text FROM tracks t JOIN media m ON m.id=t.medium_id
		JOIN releases r ON r.id=m.release_id WHERE t.id=$1::uuid AND t.source_status='present' FOR UPDATE OF r`, trackID).Scan(&releaseID)
	if errors.Is(err, sql.ErrNoRows) {
		return TrackCorrectionState{}, catalog.ErrTrackNotFound
	}
	if err != nil {
		return TrackCorrectionState{}, err
	}
	var id string
	err = tx.QueryRowContext(ctx, `SELECT t.id::text FROM tracks t JOIN media m ON m.id=t.medium_id
		WHERE t.id=$1::uuid AND m.release_id=$2::uuid AND t.source_status='present' FOR UPDATE OF t`, trackID, releaseID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return TrackCorrectionState{}, catalog.ErrTrackNotFound
	}
	if err != nil {
		return TrackCorrectionState{}, err
	}
	return NewStore(tx).LoadTrackCorrectionState(ctx, id)
}

func TrackCorrectionExecutor(request TrackCorrectionRequest) operations.Executor {
	return func(ctx context.Context, tx *sql.Tx, operationID string) (operations.Outcome, error) {
		state, err := lockTrackCorrectionState(ctx, tx, request.TrackID)
		if errors.Is(err, catalog.ErrTrackNotFound) || (err == nil && request.ReleaseID != "" && !strings.EqualFold(state.ReleaseID, request.ReleaseID)) {
			return operations.Outcome{}, operations.NotFound("not_found", "曲目不存在")
		}
		if err != nil {
			return operations.Outcome{}, err
		}
		if state.Revision != request.ExpectedRevision {
			return operations.Outcome{}, operations.Conflict("revision_conflict", "这首曲目刚被修改过，请刷新后再试")
		}
		changes := map[string]*catalog.CorrectionIntent{}
		for _, field := range catalog.EditableTrackFields {
			if change, ok := request.Changes[field.Name]; ok {
				changes[field.Name] = nextIntent(field, change)
			}
		}
		return applyTrackCorrection(ctx, tx, operationID, state, changes, "", nil)
	}
}

type trackCorrectionRecord struct {
	TrackID    string `json:"track_id"`
	TrackTitle string `json:"track_title"`
	correctionRecordState
}

func (s TrackCorrectionState) snapshot(changes map[string]*catalog.CorrectionIntent) trackCorrectionRecord {
	record := trackCorrectionRecord{TrackID: s.TrackID, correctionRecordState: correctionRecordState{
		Fields: map[string]*catalog.CorrectionIntent{}, Effective: map[string]any{},
	}}
	for _, f := range s.Fields {
		if f.Field == "title" {
			record.TrackTitle = f.EffectiveValue.(string)
		}
		if _, changed := changes[f.Field]; changed {
			record.Fields[f.Field] = f.Correction
			record.Effective[f.Field] = f.EffectiveValue
		}
	}
	return record
}

func applyTrackCorrection(ctx context.Context, tx *sql.Tx, operationID string, state TrackCorrectionState, changes map[string]*catalog.CorrectionIntent, undoID string, written map[string]*catalog.CorrectionIntent) (operations.Outcome, error) {
	for _, f := range state.Fields {
		intent, requested := changes[f.Field]
		if !requested {
			continue
		}
		if undoID == "" && reflect.DeepEqual(intent, f.Correction) {
			delete(changes, f.Field)
			continue
		}
		restoreAbsent := undoID != "" && written[f.Field] == nil
		owner := undoID
		if restoreAbsent {
			owner = ""
		}
		err := writeManualIntent(ctx, tx, LayerField{Target: "track", ID: state.TrackID, Field: f.Field, Layer: "manual"}, intent, operationID, owner, restoreAbsent)
		if err != nil {
			return operations.Outcome{}, err
		}
	}
	if len(changes) == 0 {
		return operations.Outcome{}, operations.Invalid("no_changes", "没有需要修改的内容")
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tracks SET edit_revision=edit_revision+1 WHERE id=$1::uuid`, state.TrackID); err != nil {
		return operations.Outcome{}, err
	}
	_, artistChanged := changes["artist"]
	_, rolesChanged := changes["role_credits"]
	if err := refreshGovernedTrack(ctx, tx, state.ReleaseID, state.TrackID, artistChanged || rolesChanged); err != nil {
		return operations.Outcome{}, err
	}
	next, err := NewStore(tx).LoadTrackCorrectionState(ctx, state.TrackID)
	if err != nil {
		return operations.Outcome{}, err
	}
	return operations.Outcome{TargetType: operations.TargetRelease, TargetID: state.ReleaseID,
		ExpectedRevision: state.Revision, ResultRevision: next.Revision,
		Before: state.snapshot(changes), After: next.snapshot(changes),
		Response: TrackCorrectionResult{TrackCorrectionState: next, OperationID: operationID}}, nil
}

func refreshGovernedTrack(ctx context.Context, tx *sql.Tx, releaseID, trackID string, artistChanged bool) error {
	if err := fieldlayers.RefreshTracks(ctx, tx, []string{trackID}); err != nil {
		return err
	}
	if artistChanged {
		if err := artistgraph.Refresh(ctx, tx, []string{releaseID}); err != nil {
			return err
		}
	}
	return searchindex.RefreshTrack(ctx, tx, trackID)
}
