CREATE TABLE artist_manual_aliases (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    artist_id uuid NOT NULL REFERENCES artists(id),
    name text NOT NULL CHECK (octet_length(name) BETWEEN 1 AND 4096),
    name_hash bytea NOT NULL CHECK (name_hash=sha256(convert_to(name,'UTF8'))),
    operation_id uuid REFERENCES operations(id) DEFERRABLE INITIALLY DEFERRED,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (artist_id,name_hash)
);

-- 按名字列表相同的绑定、作用域与重定向规则补齐历史主名。
WITH RECURSIVE family(root,id) AS (
    SELECT artist_id,artist_id FROM artist_overrides WHERE display_name IS NOT NULL
    UNION SELECT f.root,o.artist_id FROM family f JOIN artist_overrides o ON o.redirect_artist_id=f.id
)
INSERT INTO artist_manual_aliases(artist_id,name,name_hash)
SELECT o.artist_id,o.display_name,sha256(convert_to(o.display_name,'UTF8'))
FROM artist_overrides o WHERE o.display_name IS NOT NULL AND NOT EXISTS (
    SELECT FROM artist_names n JOIN artist_name_keys k ON k.id=n.key_id
    LEFT JOIN artist_name_bindings b ON b.key_id=k.id
    WHERE n.spelling_hash=sha256(convert_to(o.display_name,'UTF8')) AND n.spelling=o.display_name AND (
        EXISTS (SELECT FROM family f WHERE f.root=o.artist_id AND f.id=coalesce(b.artist_id,k.initial_artist_id))
        OR EXISTS (SELECT FROM artist_effective_credits e JOIN artist_names en ON en.id=e.name_id
                   WHERE e.artist_id=o.artist_id AND en.key_id=n.key_id)
    )
);

ALTER TABLE artist_search_names
    DROP CONSTRAINT artist_search_names_artist_id_name_id_source_artist_id_key,
    ADD COLUMN manual_alias_id uuid REFERENCES artist_manual_aliases(id) ON DELETE CASCADE,
    ADD CONSTRAINT artist_search_names_origin_key UNIQUE NULLS NOT DISTINCT (artist_id,name_id,source_artist_id,manual_alias_id);

CREATE INDEX artist_search_names_manual_alias_idx ON artist_search_names(manual_alias_id) WHERE manual_alias_id IS NOT NULL;

ALTER TABLE operations DROP CONSTRAINT operations_type_ck;
ALTER TABLE operations ADD CONSTRAINT operations_type_ck CHECK (operation_type IN
    ('release_correction','release_auto_correction','track_correction','track_auto_correction','release_external_artwork','track_external_lyrics','external_link',
     'release_group_change','release_group_default','release_issue_review','release_claim','revert',
     'artist_merge','artist_split','artist_rename','artist_candidate_ignore','release_merge','release_auto_merge','artist_external_artwork','artist_external_bio',
     'artist_manual_image','artist_manual_bio','artist_link','local_model_grouping','model_correction','model_correction_withdrawal','curation_match_dismissal','artist_alias_add','artist_alias_remove'));
