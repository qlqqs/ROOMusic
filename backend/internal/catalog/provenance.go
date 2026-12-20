package catalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 详情按介质、曲目顺序读取显示行；来源取自同一事务内的物化行。
const fieldLayerOrder = ` ORDER BY m.position NULLS FIRST,m.id,coalesce(t.sort_position,t.position),t.id,f.field COLLATE "C"`

func (s *Store) LoadProvenance(ctx context.Context, releaseID string) ([]FieldProvenance, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT f.field,coalesce(f.track_id::text,''),f.layer,
 CASE WHEN f.layer='external' THEN f.source END,f.value,f.valid,f.shown,
 coalesce(f.evidence->>'invalid_reason',f.evidence->>'fallback_reason','')
 FROM catalog_field_layers f LEFT JOIN tracks t ON t.id=f.track_id LEFT JOIN media m ON m.id=t.medium_id
 WHERE f.release_id=$1 AND (f.track_id IS NULL OR t.source_status='present')`+fieldLayerOrder+`,f.shown DESC,f.rank,f.source COLLATE "C"`, releaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []FieldProvenance{}
	for rows.Next() {
		var field, trackID string
		var value OverriddenValue
		var shown bool
		if err := rows.Scan(&field, &trackID, &value.Layer, &value.Source, &value.Value, &value.Valid, &shown, &value.Reason); err != nil {
			return nil, err
		}
		if field == "artwork" && string(value.Value) != "null" {
			var art struct{ Ref string }
			if err := json.Unmarshal(value.Value, &art); err != nil {
				return nil, err
			}
			if err := validateArtworkRef(art.Ref); err != nil {
				return nil, err
			}
		}
		if shown {
			result = append(result, FieldProvenance{Field: field, TrackID: trackID, FieldValue: value.FieldValue, Overridden: []OverriddenValue{}})
		} else if i := len(result) - 1; i >= 0 && result[i].Field == field && result[i].TrackID == trackID {
			result[i].Overridden = append(result[i].Overridden, value)
		}
	}
	return result, rows.Err()
}

// 证据查询单独用于管理员。模型引文的形状沿用修正记录；程序输入按推导时引用的字段、层和来源回读。
func (s *Store) layerEvidence(ctx context.Context, releaseID string) ([]ReleaseFieldEvidence, error) {
	locale := i18n.FromContext(ctx)
	rows, err := s.database.QueryContext(ctx, `WITH layers AS MATERIALIZED (
 SELECT f.*,coalesce(f.evidence->'original',f.evidence) AS detail FROM catalog_field_layers f WHERE release_id=$1
 )
 SELECT f.field,coalesce(f.track_id::text,''),f.layer,CASE WHEN f.layer='external' THEN f.source END,
 f.value,f.valid,f.shown,coalesce(f.evidence->>'invalid_reason',f.evidence->>'fallback_reason',''),
 CASE f.layer
 WHEN 'model' THEN jsonb_strip_nulls(jsonb_build_object('model',coalesce(scope.model,op.origin->>'provider',nullif(f.source,'')),
     'sources',CASE WHEN jsonb_typeof(f.detail)='array' THEN f.detail ELSE '[]'::jsonb END))
 WHEN 'external' THEN jsonb_strip_nulls(jsonb_build_object('snapshot_id',snap.id,'fetched_at',snap.fetched_at,
     'external_id',coalesce(snap.entity_id,f.detail->>'external_id')))
 WHEN 'scan' THEN jsonb_strip_nulls(jsonb_build_object('source_kind',coalesce(d.selected_source,nullif(f.source,'')),
     'field_key',coalesce(d.field_key,obs.field_name),'directory',CASE WHEN f.source LIKE 'folder%' THEN r.relative_directory END,
     'path',t.relative_path,'rule_id',d.rule_id,'candidates',coalesce(d.candidates,jsonb_build_array(f.value)),
     'confidence',d.confidence,'inferred',obs.inferred,'observed_value',obs.value,'reason',nullif(d.reason,''),
     'tags',tags.items))
 WHEN 'program' THEN jsonb_build_object('rule_id',f.source,'description',CASE f.field
     WHEN 'album_title' THEN $2::text
     WHEN 'edition' THEN $3::text WHEN 'album_types' THEN $4::text
     WHEN 'role_credits' THEN $5::text END,
     'inputs',coalesce((SELECT jsonb_agg(jsonb_build_object('field',i.field,'layer',i.layer,'value',i.value) ORDER BY ref.ord)
     FROM jsonb_array_elements(f.detail) WITH ORDINALITY ref(item,ord)
     JOIN catalog_field_layers i ON i.release_id=f.release_id AND i.track_id IS NOT DISTINCT FROM f.track_id AND i.field=ref.item->>'field'
         AND i.layer=ref.item->>'layer' AND i.source=coalesce(ref.item->>'source','')),'[]'::jsonb))
 ELSE jsonb_strip_nulls(jsonb_build_object('operation_id',f.operation_id)) END || jsonb_strip_nulls(jsonb_build_object('description',coalesce(f.evidence->'description_i18n'->$6::text,f.evidence->'description')))
 FROM layers f LEFT JOIN tracks t ON t.id=f.track_id LEFT JOIN media m ON m.id=t.medium_id
 JOIN releases r ON r.id=f.release_id
 LEFT JOIN release_field_decisions d ON f.layer='scan' AND f.track_id IS NULL AND d.release_id=f.release_id
     AND d.field_key=CASE f.field WHEN 'album_types' THEN 'album_type' ELSE coalesce(f.evidence->>'inherited_from',f.field) END
 LEFT JOIN track_observations obs ON f.layer='scan' AND obs.track_id=f.track_id AND obs.field_name=f.field
 LEFT JOIN LATERAL (
   SELECT jsonb_agg(jsonb_build_object('path',src.relative_path,'tag',a.tag_key,'quote',a.raw_value)
     ORDER BY src.relative_path COLLATE "C",a.role,a.tag_key,a.occurrence_index) AS items
   FROM media sm JOIN tracks src ON src.medium_id=sm.id JOIN artist_tag_evidence a ON a.track_id=src.id
   WHERE f.layer='scan' AND sm.release_id=f.release_id AND (
     (f.field='album_artist' AND f.track_id IS NULL AND a.role='album_artist') OR
     (src.id=f.track_id AND ((f.field='artist' AND a.role='track_artist') OR
      (f.field='role_credits' AND a.role NOT IN ('track_artist','album_artist')))))
 ) tags ON true
 LEFT JOIN external_snapshots snap ON f.layer='external' AND snap.id=(f.detail->>'snapshot_id')::uuid
 LEFT JOIN operations op ON f.layer='model' AND op.id=f.operation_id
 LEFT JOIN LATERAL (SELECT s.model FROM curation_correction_scopes s WHERE f.layer='model'
     AND s.operation_id=f.operation_id ORDER BY s.directory_key LIMIT 1) scope ON true
 `+fieldLayerOrder+`,f.rank,f.source COLLATE "C"`, releaseID,
		i18n.T("按显示的版本说明和专辑类型去掉标题末尾括注", "Removed the trailing title annotation using the displayed edition and album type.").In(locale),
		i18n.T("从标题后缀提取版本说明", "Extracted the edition from the title suffix.").In(locale),
		i18n.T("从标题后缀提取专辑类型", "Extracted the album type from the title suffix.").In(locale),
		i18n.T("按角色署名分隔规则拆分扫描原文", "Split the scanned text using role credit separators.").In(locale), locale)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fields := []ReleaseFieldEvidence{}
	for rows.Next() {
		var field ReleaseFieldEvidence
		if err := rows.Scan(&field.Field, &field.TrackID, &field.Layer, &field.Source, &field.Value, &field.Valid, &field.Shown, &field.Reason, &field.Evidence); err != nil {
			return nil, err
		}
		fields = append(fields, field)
	}
	return fields, rows.Err()
}

func (s *Store) LoadTrackDetail(ctx context.Context, id string) (ReleaseTrack, error) {
	return browseRead(ctx, s, func(snapshot *Store) (ReleaseTrack, error) {
		var releaseID string
		err := snapshot.database.QueryRowContext(ctx, `SELECT m.release_id::text FROM tracks t JOIN media m ON m.id=t.medium_id WHERE t.id=$1 AND t.source_status='present'`, id).Scan(&releaseID)
		if errors.Is(err, sql.ErrNoRows) {
			return ReleaseTrack{}, ErrTrackNotFound
		}
		if err != nil {
			return ReleaseTrack{}, err
		}
		media, err := snapshot.loadReleaseMedia(ctx, releaseID, id)
		if err != nil {
			return ReleaseTrack{}, err
		}
		return media[0].Tracks[0], nil
	})
}

func (s *Store) LoadReleaseDetail(ctx context.Context, id string) (ReleaseDetail, error) {
	return browseRead(ctx, s, func(snapshot *Store) (ReleaseDetail, error) {
		summary, err := snapshot.LoadReleaseSummary(ctx, id)
		if err != nil {
			return ReleaseDetail{}, err
		}
		header, err := snapshot.LoadReleaseHeader(ctx, id)
		if err != nil {
			return ReleaseDetail{}, err
		}
		media, err := snapshot.loadReleaseMedia(ctx, id, "")
		if err != nil {
			return ReleaseDetail{}, err
		}
		credits, err := snapshot.loadReleaseCredits(ctx, id)
		if err != nil {
			return ReleaseDetail{}, err
		}
		provenance, err := snapshot.LoadProvenance(ctx, id)
		if err != nil {
			return ReleaseDetail{}, err
		}
		description, err := snapshot.releaseDescription(ctx, id, "")
		if err != nil {
			return ReleaseDetail{}, err
		}
		return ReleaseDetail{Description: description, ReleaseDates: header.ReleaseDates, ReleaseSummary: summary, CandidateKind: header.CandidateKind, Genres: header.Genres,
			CatalogNumber: header.CatalogNumber, Label: header.Label, Barcode: header.Barcode, Media: media, Credits: credits,
			Revision: header.Revision, FieldLayers: header.FieldLayers, Provenance: provenance}, nil
	})
}

// FieldValueEvidence 只读某个字段的显示值和有效外部对照，按已有层级顺序返回完整值。
func (s *Store) FieldValueEvidence(ctx context.Context, releaseID, trackID, field string) ([]ReleaseFieldEvidence, error) {
	rows, err := s.database.QueryContext(ctx, `SELECT layer, CASE WHEN layer='external' THEN source END, value,valid,shown
        FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NOT DISTINCT FROM NULLIF($2,'')::uuid AND field=$3
        AND (shown OR (layer='external' AND valid)) ORDER BY rank,source COLLATE "C"`, releaseID, trackID, field)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []ReleaseFieldEvidence
	for rows.Next() {
		row := ReleaseFieldEvidence{Field: field, TrackID: trackID}
		if err := rows.Scan(&row.Layer, &row.Source, &row.Value, &row.Valid, &row.Shown); err != nil {
			return nil, err
		}
		values = append(values, row)
	}
	return values, rows.Err()
}
