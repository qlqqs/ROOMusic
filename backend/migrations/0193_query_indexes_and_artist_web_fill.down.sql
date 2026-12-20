-- 恢复 0043 的列；导入时间不再有来源，恢复为空。列加在表尾会改变列序，
-- 所以其后的各列按原顺序重建：先加新列复制数据，删旧列改名，再补默认值和非空约束。
ALTER TABLE playback_zones ADD COLUMN imported_at TIMESTAMPTZ,
    ADD COLUMN headroom_restored jsonb, ADD COLUMN sample_rate_restored jsonb, ADD COLUMN downmix_restored jsonb, ADD COLUMN peq_restored jsonb,
    ADD COLUMN convolution_restored jsonb, ADD COLUMN last_played_at_restored timestamptz,
    ADD COLUMN archived_restored boolean, ADD COLUMN autoplay_restored boolean;
UPDATE playback_zones SET headroom_restored=headroom, sample_rate_restored=sample_rate, downmix_restored=downmix, peq_restored=peq,
    convolution_restored=convolution, last_played_at_restored=last_played_at,
    archived_restored=archived, autoplay_restored=autoplay;
ALTER TABLE playback_zones DROP COLUMN headroom, DROP COLUMN sample_rate, DROP COLUMN downmix, DROP COLUMN peq, DROP COLUMN convolution,
    DROP COLUMN last_played_at, DROP COLUMN archived, DROP COLUMN autoplay;
ALTER TABLE playback_zones RENAME COLUMN headroom_restored TO headroom;
ALTER TABLE playback_zones RENAME COLUMN sample_rate_restored TO sample_rate;
ALTER TABLE playback_zones RENAME COLUMN downmix_restored TO downmix;
ALTER TABLE playback_zones RENAME COLUMN peq_restored TO peq;
ALTER TABLE playback_zones RENAME COLUMN convolution_restored TO convolution;
ALTER TABLE playback_zones RENAME COLUMN last_played_at_restored TO last_played_at;
ALTER TABLE playback_zones RENAME COLUMN archived_restored TO archived;
ALTER TABLE playback_zones RENAME COLUMN autoplay_restored TO autoplay;
ALTER TABLE playback_zones
    ALTER COLUMN headroom SET DEFAULT '{"db": -3.0, "enabled": false, "clip_indicator": false}'::jsonb, ALTER COLUMN headroom SET NOT NULL,
    ALTER COLUMN sample_rate SET DEFAULT '{"filter": "linear_precise", "strategy": "none", "custom_rate": null}'::jsonb, ALTER COLUMN sample_rate SET NOT NULL,
    ALTER COLUMN downmix SET DEFAULT '{"enabled": true}'::jsonb, ALTER COLUMN downmix SET NOT NULL,
    ALTER COLUMN peq SET DEFAULT '{"bands": [], "enabled": false, "preamp_db": 0}'::jsonb, ALTER COLUMN peq SET NOT NULL,
    ALTER COLUMN convolution SET DEFAULT '{"ir_id": null, "enabled": false, "before_peq": false}'::jsonb, ALTER COLUMN convolution SET NOT NULL,
    ALTER COLUMN archived SET DEFAULT false, ALTER COLUMN archived SET NOT NULL,
    ALTER COLUMN autoplay SET DEFAULT true, ALTER COLUMN autoplay SET NOT NULL;

DROP INDEX play_history_user_recent_idx;
DROP INDEX catalog_search_track_artist_order_idx;
DROP INDEX releases_created_idx;
DROP INDEX tracks_present_created_idx;
DROP INDEX curation_model_exceptions_conversation_id_idx;
DROP INDEX curation_pending_items_conversation_id_idx;
DROP INDEX release_manual_descriptions_operation_id_idx;
DROP INDEX release_external_descriptions_operation_id_idx;

-- 未完成的全库入队随列一起丢弃，旧版本只看已入队的待定项。
ALTER TABLE curation_artist_web_queue DROP COLUMN fill_after, DROP COLUMN fill_actor;
