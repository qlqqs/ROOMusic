package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

type musicReadJob struct {
	callID, resultID, claimID string
	tool                      string
	input, ready              json.RawMessage
	attempts                  int
	caller                    tool.Caller
}

// due_at 同时用作未领取工作的计划时间和领取后的租约到期时间。
func (s *Store) claimMusicRead(ctx context.Context) (*musicReadJob, error) {
	var job musicReadJob
	err := s.db.QueryRowContext(ctx, `WITH due AS (
 SELECT q.tool_call_id,c.id AS conversation_id,c.user_id,c.mode,u.role,t.tool_name,t.input
 FROM steward_music_read_retries q JOIN steward_tool_calls t ON t.id=q.tool_call_id
 JOIN steward_messages m ON m.id=t.message_id JOIN steward_conversations c ON c.id=m.conversation_id
 JOIN users u ON u.id=c.user_id
 WHERE q.due_at<=now() AND c.status='idle'
 ORDER BY q.due_at,q.tool_call_id LIMIT 1 FOR UPDATE OF q SKIP LOCKED
) UPDATE steward_music_read_retries q SET claim_id=gen_random_uuid(),due_at=now()+interval '2 minutes',
 attempts=q.attempts+CASE WHEN q.ready_result IS NULL THEN 1 ELSE 0 END
 FROM due d WHERE q.tool_call_id=d.tool_call_id
 RETURNING q.tool_call_id,q.result_message_id,q.claim_id,q.attempts,q.ready_result::text,
 d.conversation_id,d.user_id,d.mode,d.role,d.tool_name,d.input::text`).Scan(
		&job.callID, &job.resultID, &job.claimID, &job.attempts, (*[]byte)(&job.ready), &job.caller.ConversationID,
		&job.caller.User.ID, &job.caller.Mode, &job.caller.User.Role, &job.tool, (*[]byte)(&job.input))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	job.caller.Source = tool.SourceChat
	return &job, storeError("领取管家资料补查", err)
}

// 排队、读缓存和真正出站前均重新检查。删除会话或撤销成员资格会终止后续查询。
func (s *Store) musicReadPermit(ctx context.Context, job *musicReadJob) error {
	var allowed bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (
 SELECT FROM steward_music_read_retries q JOIN steward_tool_calls t ON t.id=q.tool_call_id
 JOIN steward_messages m ON m.id=t.message_id JOIN steward_conversations c ON c.id=m.conversation_id
 JOIN users u ON u.id=c.user_id CROSS JOIN steward_instance_settings i
 WHERE q.tool_call_id=$1 AND q.claim_id=$2 AND c.id=$3 AND u.id=$4
 AND u.disabled_at IS NULL AND (u.role='admin' OR i.members_enabled))`,
		job.callID, job.claimID, job.caller.ConversationID, job.caller.User.ID).Scan(&allowed)
	if err != nil {
		return errors.Join(&tool.Error{Code: "database_unavailable", Message: "暂时无法核对补查权限"}, storeError("核对管家补查权限", err))
	}
	if !allowed {
		return &tool.Error{Code: tool.CodePermissionDenied, Message: "发起这次补查的会话或权限已失效"}
	}
	return nil
}

func (s *Store) releaseMusicRead(ctx context.Context, job *musicReadJob) error {
	_, err := s.db.ExecContext(ctx, `UPDATE steward_music_read_retries
 SET claim_id=NULL,due_at=now(),attempts=attempts-CASE WHEN ready_result IS NULL THEN 1 ELSE 0 END
 WHERE tool_call_id=$1 AND claim_id=$2`, job.callID, job.claimID)
	return storeError("交还管家补查", err)
}

func (s *Store) publishMusicRead(ctx context.Context, job *musicReadJob, result ToolCallResult) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	state, err := lockConversation(ctx, tx, job.caller.User.ID, job.caller.ConversationID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var content []byte
	var seq int64
	// 界面以原步骤的耗时统计当时实际执行的查询。
	err = tx.QueryRowContext(ctx, `SELECT m.content::text,m.sequence,t.duration_ms FROM steward_music_read_retries q
 JOIN steward_messages m ON m.id=q.result_message_id JOIN steward_tool_calls t ON t.id=q.tool_call_id
 WHERE q.tool_call_id=$1 AND q.claim_id=$2 FOR UPDATE OF q`,
		job.callID, job.claimID).Scan(&content, &seq, &result.DurationMS)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // 已删除或已由新租约接手。
	}
	if err != nil {
		return err
	}
	if state == "running" {
		// 正在生成的回答或摘要仍基于旧结果。空闲后再发布，保留已读资料以免重复出站。
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE steward_music_read_retries SET ready_result=$2::json,claim_id=NULL,due_at=now() WHERE tool_call_id=$1`, job.callID, raw); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := finishToolCall(ctx, tx, job.caller.User.ID, job.caller.ConversationID, job.callID, result); err != nil {
		return err
	}
	var message messageContent
	if err := json.Unmarshal(content, &message); err != nil {
		return err
	}
	if len(message.Content) != 1 || message.Content[0].ToolResult == nil || message.Source == nil {
		return ErrInvalidInput
	}
	message.Content[0].ToolResult.Content = string(result.Output)
	message.Content[0].ToolResult.IsError = result.Status == "failed"
	message.Source.Truncated = result.Truncated
	raw, err := json.Marshal(message)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE steward_messages SET content=$2::json WHERE id=$1`, job.resultID, raw); err != nil {
		return err
	}
	if result.RetryAt != nil {
		_, err = tx.ExecContext(ctx, `UPDATE steward_music_read_retries SET claim_id=NULL,ready_result=NULL,due_at=$2,
 attempts=attempts-CASE WHEN $3 THEN 1 ELSE 0 END WHERE tool_call_id=$1`, job.callID, *result.RetryAt, result.WaitedForQuota)
	} else {
		_, err = tx.ExecContext(ctx, `DELETE FROM steward_music_read_retries WHERE tool_call_id=$1`, job.callID)
		if err == nil {
			// 已压缩过该请求时，下次对话须重新读取本次补齐的正文。
			_, err = tx.ExecContext(ctx, `UPDATE steward_conversations c SET summary='',summary_through_message_id=NULL,summary_updated_at=NULL
 FROM steward_messages boundary WHERE c.id=$1 AND c.summary_through_message_id=boundary.id AND boundary.sequence >= $2`, job.caller.ConversationID, seq)
		}
	}
	if err != nil {
		return err
	}
	if err = touchConversation(ctx, tx, job.caller.User.ID, job.caller.ConversationID); err != nil {
		return err
	}
	return tx.Commit()
}
