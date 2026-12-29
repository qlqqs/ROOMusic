-- 同一批待执行的迁移在一个事务里：先执行前面留下的延迟外键检查，否则建触发器会因“pending trigger events”失败。
SET CONSTRAINTS ALL IMMEDIATE;

-- 每个用户每首曲目一行：次数是 play_history 里的记录数，最后播放时间是最大的 played_at。没有记录的曲目没有行。
-- 历史页、最近播放和常听从这里读，读取量随要显示的条数增长，不随播放次数增长。
CREATE TABLE play_history_track_stats (
    user_id uuid NOT NULL,
    track_id uuid NOT NULL,
    play_count bigint NOT NULL CHECK (play_count > 0),
    last_played_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, track_id)
);

-- 写入 play_history 的代码分散在几个包里，由触发器维护才能覆盖全部写法。更新等于先加新行、再减旧行。
CREATE FUNCTION play_history_refresh_track_stats() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'DELETE' THEN
        -- 累加而不是重算：并发写入同一首时，后到的在冲突行上等前一个提交，再加到它的结果上。
        INSERT INTO play_history_track_stats AS s (user_id, track_id, play_count, last_played_at)
        SELECT user_id, track_id, count(*), max(played_at) FROM new_rows
        GROUP BY user_id, track_id ORDER BY user_id, track_id
        ON CONFLICT (user_id, track_id) DO UPDATE
        SET play_count = s.play_count + excluded.play_count,
            last_played_at = GREATEST(s.last_played_at, excluded.last_played_at);
    END IF;
    IF TG_OP <> 'INSERT' THEN
        -- 先锁汇总行，再用下一条语句的新快照重算：等锁期间别人提交的播放才数得到。
        -- 两条语句都用 LATERAL 固定为逐组走索引：触发器的执行计划会缓存，不能让清空历史时选出的整表扫描留给删除一首。
        PERFORM FROM (SELECT DISTINCT user_id, track_id FROM old_rows ORDER BY user_id, track_id) o
        CROSS JOIN LATERAL (SELECT FROM play_history_track_stats s
            WHERE s.user_id = o.user_id AND s.track_id = o.track_id FOR UPDATE) locked;
        WITH remaining AS MATERIALIZED (
            SELECT o.user_id, o.track_id, h.play_count, h.last_played_at
            FROM (SELECT DISTINCT user_id, track_id FROM old_rows) o
            CROSS JOIN LATERAL (SELECT count(*) AS play_count, max(p.played_at) AS last_played_at
                FROM play_history p WHERE p.user_id = o.user_id AND p.track_id = o.track_id) h
        ), emptied AS (
            DELETE FROM play_history_track_stats s USING remaining r
            WHERE r.play_count = 0 AND s.user_id = r.user_id AND s.track_id = r.track_id
        )
        UPDATE play_history_track_stats s SET play_count = r.play_count, last_played_at = r.last_played_at
        FROM remaining r WHERE r.play_count > 0 AND s.user_id = r.user_id AND s.track_id = r.track_id;
    END IF;
    RETURN NULL;
END
$$;

-- 触发器先于回填：建触发器取得的表锁挡住其他写入，直到本事务提交，回填不会漏掉记录。
CREATE TRIGGER play_history_stats_insert AFTER INSERT ON play_history
    REFERENCING NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION play_history_refresh_track_stats();
CREATE TRIGGER play_history_stats_update AFTER UPDATE ON play_history
    REFERENCING OLD TABLE AS old_rows NEW TABLE AS new_rows FOR EACH STATEMENT EXECUTE FUNCTION play_history_refresh_track_stats();
CREATE TRIGGER play_history_stats_delete AFTER DELETE ON play_history
    REFERENCING OLD TABLE AS old_rows FOR EACH STATEMENT EXECUTE FUNCTION play_history_refresh_track_stats();

-- 播放记录随收听增长，不随曲库增长，一条语句回填即可。200 万条记录、约 40 万组时，连同外键和索引约停 5–15 秒。
INSERT INTO play_history_track_stats (user_id, track_id, play_count, last_played_at)
SELECT user_id, track_id, count(*), max(played_at) FROM play_history GROUP BY user_id, track_id;

-- 外键在回填之后加，一次联接核对全部行，不逐行检查。
-- track_id 与 play_history 一致，不级联：删除曲目前必须先删播放记录，汇总行随之由触发器删除。
ALTER TABLE play_history_track_stats
    ADD FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
    ADD FOREIGN KEY (track_id) REFERENCES tracks(id);

-- 历史页与最近播放按这个顺序取页。
CREATE INDEX play_history_track_stats_recent_idx ON play_history_track_stats(user_id, last_played_at DESC, track_id);
-- 删除曲目时核对外键。
CREATE INDEX play_history_track_stats_track_id_idx ON play_history_track_stats(track_id);
