CREATE TABLE steward_music_read_retries (
    tool_call_id uuid PRIMARY KEY REFERENCES steward_tool_calls(id) ON DELETE CASCADE,
    result_message_id uuid NOT NULL UNIQUE REFERENCES steward_messages(id) ON DELETE CASCADE,
    due_at timestamptz NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    claim_id uuid,
    -- 工具已返回而会话又开始运行时，暂存结果，等空闲后更新原消息。
    ready_result json
);
CREATE INDEX steward_music_read_retries_due ON steward_music_read_retries(due_at,tool_call_id);
