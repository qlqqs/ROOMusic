-- 与旧运行时按相同顺序锁定会话和队列，把升级前最后一次写入也计入本次迁移。
LOCK TABLE steward_conversations IN EXCLUSIVE MODE;
LOCK TABLE steward_music_read_retries IN ACCESS EXCLUSIVE MODE;

-- 旧版把已查回、等会话空闲再发布的结果放在 ready_result。
-- 其中带 RetryAt 的记录只保存了下次尝试时间。
WITH final_results AS (
    SELECT tool_call_id, result_message_id,
           CASE WHEN ready_result->>'RetryAt' IS NULL THEN ready_result END AS ready
    FROM steward_music_read_retries
), updated_calls AS (
    UPDATE steward_tool_calls t
    SET status = COALESCE(f.ready->>'Status', 'failed'),
        error_code = CASE WHEN f.ready IS NULL THEN 'source_unavailable' ELSE f.ready->>'ErrorCode' END,
        output = COALESCE(f.ready->'Output', '{"code":"source_unavailable","message":"这次查询没查完，需要时可以再查。"}'::json),
        truncated = COALESCE((f.ready->>'Truncated')::boolean, false)
    FROM final_results f
    WHERE t.id = f.tool_call_id
    RETURNING f.result_message_id, t.status, t.output, t.truncated
), updated_messages AS (
    UPDATE steward_messages m
    SET content = jsonb_set(
        jsonb_set(m.content::jsonb, '{content,0,tool_result}',
            (m.content #> '{content,0,tool_result}')::jsonb
            || jsonb_build_object('content', t.output::text, 'is_error', t.status = 'failed')),
        '{source,truncated}', to_jsonb(t.truncated))::json
    FROM updated_calls t
    WHERE m.id = t.result_message_id
    RETURNING m.conversation_id, m.sequence
)
UPDATE steward_conversations c
SET summary = '', summary_through_message_id = NULL, summary_updated_at = NULL
FROM steward_messages boundary
WHERE c.summary_through_message_id = boundary.id
  AND EXISTS (SELECT FROM updated_messages m WHERE m.conversation_id = c.id AND m.sequence <= boundary.sequence);

DROP TABLE steward_music_read_retries;
