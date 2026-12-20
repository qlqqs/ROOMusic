-- 全库艺人网页查找改为后台分页入队：请求只登记入队任务，模型调度器每页单独提交并推进 fill_after。
-- fill_actor 非空表示入队尚未完成；停止或入队完成时两列清空。
ALTER TABLE curation_artist_web_queue
    ADD COLUMN fill_actor uuid REFERENCES users(id) ON DELETE SET NULL,
    ADD COLUMN fill_after uuid;

-- 全库重做收尾在目录写锁内按操作删除专辑介绍，外键列需要索引。
CREATE INDEX release_external_descriptions_operation_id_idx ON release_external_descriptions(operation_id);
CREATE INDEX release_manual_descriptions_operation_id_idx ON release_manual_descriptions(operation_id);

-- 删除管家会话时置空引用它的待定项与模型例外。
CREATE INDEX curation_pending_items_conversation_id_idx ON curation_pending_items(conversation_id) WHERE conversation_id IS NOT NULL;
CREATE INDEX curation_model_exceptions_conversation_id_idx ON curation_model_exceptions(conversation_id) WHERE conversation_id IS NOT NULL;

-- 歌曲页按加入时间排序：文件建立时间与缺值时退回的发行 created_at 各走一路索引。
CREATE INDEX tracks_present_created_idx ON tracks(source_created_at DESC, id)
    WHERE source_status='present' AND source_created_at IS NOT NULL;
CREATE INDEX releases_created_idx ON releases(created_at DESC, id);

-- 歌曲页按艺人排序：首位曲目艺人的归一值。取前 128 字，避免超长值超出索引行上限。
CREATE INDEX catalog_search_track_artist_order_idx ON catalog_search_values((left(normalized_value, 128)) COLLATE "C", track_id)
    WHERE field='track_artist' AND position=1;

-- Subsonic 最近播放专辑按播放时间倒序分批读取。
CREATE INDEX play_history_user_recent_idx ON play_history(user_id, played_at DESC, id DESC);

-- 旧队列导入已删除（决定 D19），不再有代码读写。
ALTER TABLE playback_zones DROP COLUMN imported_at;
