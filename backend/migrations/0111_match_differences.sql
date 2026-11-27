ALTER TABLE curation_release_match_results
    ADD COLUMN accepted_differences text[] NOT NULL DEFAULT '{}',
    ADD COLUMN found_via_hint boolean NOT NULL DEFAULT false;

UPDATE curation_release_match_results r SET found_via_hint=true
FROM curation_work_states s
WHERE s.subject='release' AND s.target_id=r.release_id AND s.status='matched'
  AND r.source='musicbrainz' AND r.status='matched' AND s.result->>'method'='model';
