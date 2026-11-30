package runtime

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const syntheticMusicSearch = `{"entity":"release","query":"合成唱片","limit":3}`
const syntheticMusicDetails = `{"entity":"release","mbid":"83b23722-aadd-4d4d-9c87-4d4c5bd9453a","include":["recordings","labels"],"offset":25}`

func startMusicRead(t *testing.T, store *Store, user, name string, handler tool.Handler) (*Runner, *fakeProvider, ConversationDetail) {
	t.Helper()
	c, err := store.CreateConversation(t.Context(), user, "合成资料补查", "model")
	mustStore(t, err)
	return runMusicRead(t, store, c, name, handler)
}

func runMusicRead(t *testing.T, store *Store, c Conversation, name string, handler tool.Handler) (*Runner, *fakeProvider, ConversationDetail) {
	t.Helper()
	ctx := t.Context()
	registry := tool.NewRegistry()
	args := syntheticMusicSearch
	if name == "get_music_metadata" {
		args = syntheticMusicDetails
	}
	mustStore(t, registry.Register(tool.Definition{Name: name, Scope: tool.ScopeRead, MinRole: tool.RoleMember, Untrusted: true,
		Input: json.RawMessage(`{"type":"object","properties":{"entity":{"type":"string"},"query":{"type":"string"},"limit":{"type":"integer"},"mbid":{"type":"string"},"include":{"type":"array","items":{"type":"string"}},"offset":{"type":"integer"}},"required":["entity"]}`), Output: json.RawMessage(`{}`), Handler: handler}))
	adapter := &fakeProvider{next: func(_ context.Context, step int, _ provider.Request) ([]provider.Event, error) {
		if step == 1 {
			return []provider.Event{modelCall(name, args), modelDone(provider.FinishToolCalls)}, nil
		}
		return []provider.Event{{Type: provider.EventText, Text: "合成核对说明"}, modelDone(provider.FinishNormal)}, nil
	}}
	params := runParams(adapter)
	params.Caller.User.ID, params.ConversationID = c.UserID, c.ID
	runner := NewRunner(store, registry, slog.Default())
	runner.musicReadRetries = true
	mustStore(t, runner.Run(ctx, params, func(Event) {}))
	detail, err := store.GetConversation(ctx, c.UserID, c.ID)
	mustStore(t, err)
	return runner, adapter, detail
}

func dueMusicRead(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	_, err := db.Exec(`UPDATE steward_music_read_retries SET due_at=now() WHERE tool_call_id=$1`, id)
	mustStore(t, err)
}

func TestPostgreSQLStewardMusicReadRecovery(t *testing.T) {
	db, store, user, other := runtimeDatabase(t)
	ctx := t.Context()
	reads := 0
	service, model, initial := startMusicRead(t, store, user, "search_music_metadata", func(_ context.Context, caller tool.Caller, args json.RawMessage) (json.RawMessage, error) {
		reads++
		if reads == 1 {
			return nil, temporaryMusicToolError()
		}
		if caller.User.ID != user || caller.Source != tool.SourceChat || string(args) != syntheticMusicSearch {
			t.Fatalf("补查参数或身份有误 %#v %s", caller, args)
		}
		// 查询发出后，新的一轮聊天已读入旧历史。
		mustStore(t, store.AcquireConversation(ctx, user, caller.ConversationID))
		return json.RawMessage(`{"results":[{"title":"合成补查结果"}]}`), nil
	})
	c := initial.Conversation.ID
	call := initial.Messages[1].ToolCalls[0]
	if call.ErrorCode == nil || *call.ErrorCode != musicReadPending || !bytes.Contains(call.Output, []byte("retry_at")) {
		t.Fatalf("首次超时没有计划补查 %+v", call)
	}
	const initialDurationMS = 20_000
	_, err := db.ExecContext(ctx, `UPDATE steward_tool_calls SET duration_ms=$2 WHERE id=$1`, call.ID, initialDurationMS)
	mustStore(t, err)
	mustStore(t, store.SaveSummary(ctx, user, c, "合成待查摘要", initial.Messages[2].ID))
	if _, err := store.GetConversation(ctx, other, c); !errors.Is(err, ErrNotFound) {
		t.Fatalf("另一用户读取会话 %v", err)
	}
	freshStore := NewStore(db)
	restarted := NewRunner(freshStore, service.registry, slog.Default())
	dueMusicRead(t, db, call.ID)
	found, err := restarted.retryNextMusicRead(ctx, freshStore)
	mustStore(t, err)
	if !found || reads != 2 {
		t.Fatalf("重启后未补查，读取次数 %d", reads)
	}
	detail, err := store.GetConversation(ctx, user, c)
	mustStore(t, err)
	if detail.Messages[1].ToolCalls[0].Status != "failed" || detail.Summary.Text == "" {
		t.Fatal("正在运行的聊天读取到了混合历史")
	}
	mustStore(t, store.ReleaseConversation(ctx, user, c))
	found, err = restarted.retryNextMusicRead(ctx, freshStore)
	mustStore(t, err)
	if !found || reads != 2 || len(model.requests) != 2 {
		t.Fatalf("发布结果重复出站 %d 或调用了模型 %d 次", reads, len(model.requests))
	}
	detail, err = store.GetConversation(ctx, user, c)
	mustStore(t, err)
	done := detail.Messages[1].ToolCalls[0]
	if done.DurationMS == nil || *done.DurationMS != initialDurationMS {
		t.Fatalf("成功补查改变了原先的查询耗时：%v", done.DurationMS)
	}
	var history messageContent
	mustStore(t, json.Unmarshal(detail.Messages[2].Content, &history))
	if done.Status != "succeeded" || done.ErrorCode != nil || !done.Untrusted || !bytes.Contains(done.Output, []byte(`"retried":true`)) ||
		history.Content[0].ToolResult.IsError || history.Content[0].ToolResult.Content != string(done.Output) || history.Source == nil || !history.Source.Untrusted ||
		detail.Summary.ThroughMessageID != nil || detail.Summary.Text != "" {
		t.Fatalf("补查后记录、模型历史或摘要未同步 %+v %+v", done, detail.Summary)
	}
	found, err = restarted.retryNextMusicRead(ctx, freshStore)
	mustStore(t, err)
	if found {
		t.Fatal("已完成的补查被重复执行")
	}
}

func TestPostgreSQLStewardMusicReadLeaseAndExhaustion(t *testing.T) {
	db, store, user, _ := runtimeDatabase(t)
	ctx := t.Context()
	later := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	attempts := 0
	service, _, detail := startMusicRead(t, store, user, "get_music_metadata", func(_ context.Context, _ tool.Caller, args json.RawMessage) (json.RawMessage, error) {
		attempts++
		if string(args) != syntheticMusicDetails {
			t.Fatalf("补查遗失了原来的版本号、字段或分页 %s", args)
		}
		return nil, &tool.Error{Code: "rate_limited", SourceRetryAt: &later}
	})
	c := detail.Conversation.ID
	call := detail.Messages[1].ToolCalls[0]
	if call.DurationMS == nil {
		t.Fatal("首次查询未记录耗时")
	}
	var planned time.Time
	mustStore(t, db.QueryRow(`SELECT due_at FROM steward_music_read_retries WHERE tool_call_id=$1`, call.ID).Scan(&planned))
	if !planned.Equal(later) {
		t.Fatalf("未沿用 Retry-After: %v", planned)
	}
	dueMusicRead(t, db, call.ID)
	old, err := store.claimMusicRead(ctx)
	mustStore(t, err)
	if old == nil {
		t.Fatal("漏领")
	}
	other, err := store.claimMusicRead(ctx)
	mustStore(t, err)
	if other != nil {
		t.Fatal("同一请求被两个工作者同时领取")
	}
	dueMusicRead(t, db, call.ID)
	found, err := service.retryNextMusicRead(ctx, store)
	mustStore(t, err)
	if !found {
		t.Fatal("租约到期后未接手")
	}
	mustStore(t, store.publishMusicRead(ctx, old, ToolCallResult{Status: "succeeded", Output: json.RawMessage(`{"stale":true}`)}))
	var failure string
	var durationMS int64
	mustStore(t, db.QueryRow(`SELECT error_code,duration_ms FROM steward_tool_calls WHERE id=$1`, call.ID).Scan(&failure, &durationMS))
	if durationMS != *call.DurationMS {
		t.Fatalf("补查等待中，原查询耗时从 %d 变为 %d", *call.DurationMS, durationMS)
	}
	if failure != musicReadPending {
		t.Fatalf("旧租约覆盖了待查结果 %s", failure)
	}
	dueMusicRead(t, db, call.ID)
	found, err = service.retryNextMusicRead(ctx, store)
	mustStore(t, err)
	final, err := store.GetConversation(ctx, user, c)
	mustStore(t, err)
	finalCall := final.Messages[1].ToolCalls[0]
	if finalCall.DurationMS == nil || *finalCall.DurationMS != *call.DurationMS {
		t.Fatalf("用尽补查次数后没有保留原查询耗时：%v", finalCall.DurationMS)
	}
	if !found || attempts != 3 || finalCall.ErrorCode == nil || *finalCall.ErrorCode != musicReadFailed || !bytes.Contains(finalCall.Output, []byte("还没查完")) {
		t.Fatalf("用尽后结果错误 %+v, 查询次数 %d", finalCall, attempts)
	}
}

func TestPostgreSQLStewardMusicReadChatInCurationConversation(t *testing.T) {
	db, store, _, admin := runtimeDatabase(t)
	ctx := t.Context()
	conversation, err := store.CreateCurationConversation(ctx, admin, "合成整理记录", "model")
	mustStore(t, err)
	reads := 0
	service, _, detail := runMusicRead(t, store, conversation, "search_music_metadata", func(_ context.Context, caller tool.Caller, _ json.RawMessage) (json.RawMessage, error) {
		reads++
		if caller.Source != tool.SourceChat {
			t.Fatalf("人工提问的资料查询来源为 %q", caller.Source)
		}
		if reads == 1 {
			return nil, temporaryMusicToolError()
		}
		return json.RawMessage(`{"results":[]}`), nil
	})
	call := detail.Messages[1].ToolCalls[0]
	if call.ErrorCode == nil || *call.ErrorCode != musicReadPending {
		t.Fatalf("人工提问没有登记补查：%+v", call)
	}
	dueMusicRead(t, db, call.ID)
	found, err := service.retryNextMusicRead(ctx, store)
	mustStore(t, err)
	current, err := store.GetConversation(ctx, admin, conversation.ID)
	mustStore(t, err)
	if !found || reads != 2 || current.Messages[1].ToolCalls[0].Status != "succeeded" {
		t.Fatalf("整理记录中的人工提问没有完成补查，读取次数 %d，%+v", reads, current.Messages[1].ToolCalls[0])
	}
}

func TestPostgreSQLStewardMusicReadPermissionAndDelete(t *testing.T) {
	db, store, user, _ := runtimeDatabase(t)
	ctx := t.Context()
	reads := 0
	handler := func(context.Context, tool.Caller, json.RawMessage) (json.RawMessage, error) {
		reads++
		return nil, temporaryMusicToolError()
	}
	service, _, kept := startMusicRead(t, store, user, "get_music_metadata", handler)
	_, _, deleted := startMusicRead(t, store, user, "search_music_metadata", handler)
	mustStore(t, store.DeleteConversation(ctx, user, deleted.Conversation.ID))
	dueMusicRead(t, db, kept.Messages[1].ToolCalls[0].ID)
	_, err := db.Exec(`UPDATE users SET disabled_at=now() WHERE id=$1`, user)
	mustStore(t, err)
	found, err := service.retryNextMusicRead(ctx, store)
	mustStore(t, err)
	detail, err := store.GetConversation(ctx, user, kept.Conversation.ID)
	mustStore(t, err)
	call := detail.Messages[1].ToolCalls[0]
	var pending int
	mustStore(t, db.QueryRow(`SELECT count(*) FROM steward_music_read_retries`).Scan(&pending))
	if !found || reads != 2 || pending != 0 || call.ErrorCode == nil || *call.ErrorCode != string(tool.CodePermissionDenied) {
		t.Fatalf("撤销权限/删除会话后仍有补查: 读取 %d，待查 %d，%+v", reads, pending, call)
	}
}

func TestPostgreSQLStewardMusicReadShutdown(t *testing.T) {
	db, store, user, _ := runtimeDatabase(t)
	ctx := t.Context()
	worker, stop := context.WithCancel(ctx)
	defer stop()
	reads := 0
	service, _, detail := startMusicRead(t, store, user, "get_music_metadata", func(call context.Context, _ tool.Caller, _ json.RawMessage) (json.RawMessage, error) {
		reads++
		switch reads {
		case 1:
			return nil, temporaryMusicToolError()
		case 2:
			stop()
			<-call.Done()
			return nil, call.Err()
		default:
			return json.RawMessage(`{"metadata":{"title":"重启后补齐"}}`), nil
		}
	})
	call := detail.Messages[1].ToolCalls[0]
	dueMusicRead(t, db, call.ID)
	found, err := service.retryNextMusicRead(worker, store)
	mustStore(t, err)
	var attempts int
	var claim sql.NullString
	mustStore(t, db.QueryRow(`SELECT attempts,claim_id FROM steward_music_read_retries WHERE tool_call_id=$1`, call.ID).Scan(&attempts, &claim))
	if !found || attempts != 0 || claim.Valid {
		t.Fatalf("停机后未交还原请求，次数 %d，已领取 %v", attempts, claim.Valid)
	}
	found, err = service.retryNextMusicRead(ctx, NewStore(db))
	mustStore(t, err)
	if !found || reads != 3 {
		t.Fatalf("重启后没有按原条件继续，读取次数 %d", reads)
	}
}

func TestPostgreSQLStewardMusicReadLocalQuota(t *testing.T) {
	db, store, user, _ := runtimeDatabase(t)
	ctx := t.Context()
	resets := time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond)
	calls := 0
	service, _, initial := startMusicRead(t, store, user, "search_music_metadata", func(context.Context, tool.Caller, json.RawMessage) (json.RawMessage, error) {
		calls++
		switch calls {
		case 1:
			return nil, temporaryMusicToolError()
		case 2:
			return nil, &tool.Error{Code: "rate_limited", QuotaResetsAt: &resets}
		default:
			return json.RawMessage(`{"results":[]}`), nil
		}
	})
	id := initial.Messages[1].ToolCalls[0].ID
	dueMusicRead(t, db, id)
	_, err := service.retryNextMusicRead(ctx, store)
	mustStore(t, err)
	var attempts int
	var due time.Time
	mustStore(t, db.QueryRow(`SELECT attempts,due_at FROM steward_music_read_retries WHERE tool_call_id=$1`, id).Scan(&attempts, &due))
	if attempts != 0 || !due.Equal(resets) {
		t.Fatalf("本机额度等待被算成出站失败，已试 %d 次，下次 %v", attempts, due)
	}
	dueMusicRead(t, db, id)
	_, err = service.retryNextMusicRead(ctx, store)
	mustStore(t, err)
	detail, err := store.GetConversation(ctx, user, initial.Conversation.ID)
	mustStore(t, err)
	if call := detail.Messages[1].ToolCalls[0]; call.Status != "succeeded" || calls != 3 {
		t.Fatalf("额度恢复后未完成原查询，状态 %s，共 %d 次", call.Status, calls)
	}
}
