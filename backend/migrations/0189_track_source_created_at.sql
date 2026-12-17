ALTER TABLE tracks ADD COLUMN source_created_at TIMESTAMPTZ NULL;
ALTER TABLE scan_observations ADD COLUMN source_created_at TIMESTAMPTZ NULL;

CREATE OR REPLACE VIEW track_effective AS
SELECT t.id,t.medium_id,CASE WHEN pg_input_is_valid(v.fields->>'track_number','integer') THEN (v.fields->>'track_number')::integer ELSE t.position END AS position,
    coalesce(v.fields->>'title','') AS title,coalesce(v.fields->>'artist','') AS artist,
    (v.fields->>'disc_number')::integer AS disc_number,t.source_root_id,t.relative_path,t.source_status,t.observed_at,
    t.source_kind,t.source_identity,(v.fields->>'duration_ms')::float8/1000 AS duration_seconds,t.codec,t.sample_rate,t.channels,t.bitrate,
    t.cue_sheet_path,t.cue_parent_relative_path,t.cue_referenced_file,t.cue_index_frames,t.cue_end_frames,v.fields->'isrc'->>0 AS cue_isrc,
    t.bit_depth,t.content_fingerprint,t.source_size,t.source_modified_at,(SELECT f.value #>> '{}' FROM catalog_field_layers f WHERE f.track_id=t.id AND f.field='lyrics' AND f.shown) AS lyrics,t.lyrics_source,
    v.fields->'works'->0->>'title' AS work_title,t.work_catalog,t.work_index,t.movement_number,t.movement_title,t.work_source,t.edit_revision,t.scan_tags,t.sort_position,t.source_created_at
FROM tracks t CROSS JOIN LATERAL (
    SELECT jsonb_object_agg(field,value) AS fields FROM catalog_field_layers WHERE track_id=t.id AND shown AND field<>'lyrics'
) v;
