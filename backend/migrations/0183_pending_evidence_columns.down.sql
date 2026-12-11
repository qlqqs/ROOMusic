DROP INDEX curation_open_artist_pair_idx;
DROP INDEX curation_local_directory_idx;
DROP INDEX curation_local_release_ids_idx;
ALTER TABLE curation_pending_items
    DROP COLUMN judgement_question,
    DROP COLUMN identity_artist_b,
    DROP COLUMN identity_artist_a,
    DROP COLUMN original_item_id,
    DROP COLUMN has_redo,
    DROP COLUMN local_directory_key,
    DROP COLUMN member_release_ids,
    DROP COLUMN pair_high,
    DROP COLUMN pair_low,
    DROP COLUMN rejudge_requested,
    DROP COLUMN rejudge_operation_id,
    DROP COLUMN has_verdict;

CREATE INDEX curation_local_member_idx ON curation_pending_items USING gin ((evidence->'release_ids'))
    WHERE kind='local_cleanup';
