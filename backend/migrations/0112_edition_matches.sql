ALTER TABLE curation_release_match_results ADD COLUMN multiple_editions boolean NOT NULL DEFAULT false,
    ADD COLUMN match_operation_id uuid REFERENCES operations(id);

UPDATE curation_release_match_results r SET match_operation_id=(
    SELECT l.operation_id FROM external_links l WHERE l.source=r.source AND l.object_id=r.release_id
    AND l.object_type IN ('release','release_group_match') ORDER BY l.object_type LIMIT 1
) WHERE r.source='musicbrainz' AND r.status='matched';

-- 旧摘要认组必有多个通过版。程序逐版核对后未接受版次差异的结构认组也满足此条件。
UPDATE curation_release_match_results r SET multiple_editions=true
FROM curation_work_states s
WHERE s.subject='release' AND s.target_id=r.release_id AND r.source='musicbrainz'
  AND r.status='matched' AND s.result->>'level'='release_group'
  AND (s.result->>'rule'='unique_group' OR
       s.result->>'rule'='structure' AND s.result->>'method'<>'model' AND
       NOT r.accepted_differences && ARRAY['barcode_mismatch','catalog_mismatch','media_format_mismatch']);

CREATE VIEW curation_edition_matches AS
SELECT r.release_id, l.operation_id, l.object_type, l.external_id,
       CASE WHEN l.object_type='release' THEN 'release' ELSE 'release_group' END AS level,
       r.accepted_differences, r.multiple_editions OR
         r.accepted_differences && ARRAY['barcode_mismatch','catalog_mismatch','media_format_mismatch'] AS version_uncertain,
       cardinality(r.accepted_differences)>0 OR r.multiple_editions AS relaxed,
       coalesce(r.checked_at,o.created_at) AS checked_at
FROM curation_release_match_results r
JOIN LATERAL (
    SELECT x.operation_id,x.object_type,x.external_id FROM external_links x
    WHERE x.source=r.source AND x.object_id=r.release_id AND x.object_type IN ('release','release_group_match')
    ORDER BY x.object_type LIMIT 1
) l ON l.operation_id=r.match_operation_id
JOIN operations o ON o.id=l.operation_id
WHERE r.source='musicbrainz' AND r.status='matched' AND r.selection IS NULL
  AND o.origin->>'source'='curation' AND o.origin->>'provider'<>'steward'
  AND NOT o.origin ? 'confirmed_by';

CREATE TABLE operations_match_writes (
    operation_id uuid PRIMARY KEY REFERENCES operations(id) ON DELETE CASCADE,
    match_operation_id uuid NOT NULL REFERENCES operations(id) ON DELETE CASCADE
);
CREATE INDEX operations_match_writes_owner_idx ON operations_match_writes(match_operation_id);

-- 历史补值沿用对应的发行、来源、批次或会话、依据；只恢复能对应到同一次自动整理的操作。
INSERT INTO operations_match_writes(operation_id,match_operation_id)
SELECT o.id,a.id
FROM curation_edition_matches m JOIN operations a ON a.id=m.operation_id
JOIN operations o ON o.target_id=a.target_id AND o.actor_id=a.actor_id AND o.created_at>=a.created_at
  AND o.origin->>'source'='curation' AND o.origin->>'provider'=a.origin->>'provider'
  AND o.origin->>'provider_kind'=a.origin->>'provider_kind'
  AND (o.batch_id=a.batch_id OR o.origin->>'conversation_id'=a.origin->>'conversation_id')
  AND (o.origin->>'basis'=a.origin->>'basis' OR starts_with(o.origin->>'basis',(a.origin->>'basis') || '，曲名取自发行 '))
  AND o.operation_type IN ('release_auto_correction','track_auto_correction','release_group_change');

CREATE TABLE curation_match_revert_receipts (
    actor_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    request_key uuid NOT NULL,
    scope text NOT NULL,
    match_ids uuid[],
    processed integer NOT NULL DEFAULT 0,
    pages jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (actor_id, request_key)
);

UPDATE curation_work_states s SET next_attempt_at=m.checked_at + interval '90 days'
FROM curation_edition_matches m
WHERE s.subject='release' AND s.target_id=m.release_id AND s.status='matched' AND s.next_attempt_at IS NULL
  AND (m.level='release_group' OR m.version_uncertain);
