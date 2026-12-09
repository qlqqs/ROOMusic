CREATE INDEX operations_projection_unbatched_idx ON operations(created_at DESC)
    WHERE batch_id IS NULL AND operation_type <> 'model_correction'
      AND (operation_type <> 'release_group_change' OR origin->>'provider' IS DISTINCT FROM 'local_tracks');
CREATE INDEX operations_projection_batch_idx ON operations(batch_id, created_at DESC)
    WHERE batch_id IS NOT NULL AND operation_type <> 'model_correction';
CREATE INDEX scan_runs_finished_idx ON scan_runs(finished_at DESC) WHERE finished_at IS NOT NULL;
CREATE INDEX curation_work_manual_queue_idx ON curation_work_states(manual_requested_at DESC)
    WHERE needs_work AND manual_requested_at IS NOT NULL AND manual_requested_at IS DISTINCT FROM redo_requested_at;
