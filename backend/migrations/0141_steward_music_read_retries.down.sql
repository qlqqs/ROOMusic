-- 降级后旧版无法继续补查，把排队状态还原成可重新发起的来源失败。
WITH failed AS (
    SELECT tool_call_id,result_message_id,
           '{"code":"source_unavailable","message":"资料还没查完，请稍后重试"}'::jsonb AS reason
    FROM steward_music_read_retries
), changed AS (
    UPDATE steward_tool_calls t SET output=f.reason::json,error_code='source_unavailable'
    FROM failed f WHERE t.id=f.tool_call_id RETURNING f.result_message_id,f.reason
)
UPDATE steward_messages m SET content=jsonb_set(m.content::jsonb,'{content,0,tool_result,content}',to_jsonb(c.reason::text))::json
FROM changed c WHERE m.id=c.result_message_id;
DROP TABLE steward_music_read_retries;
