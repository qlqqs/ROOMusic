ALTER TABLE scan_observations SET UNLOGGED;

CREATE INDEX scan_observations_artwork_scope_idx ON scan_observations
    (scan_run_id, root_id, organization_scope, md5(observation->>'artwork_scope'))
    WHERE (observation ? 'artwork' OR observation ? 'artwork_deferred');
