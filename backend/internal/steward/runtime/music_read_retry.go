package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const (
	musicReadPending = "musicbrainz_retry_pending"
	musicReadFailed  = "musicbrainz_retry_failed"
)

var musicReadDelays = [...]time.Duration{30 * time.Second, 2 * time.Minute, 10 * time.Minute}

func isMusicRead(name string) bool {
	return name == "get_music_metadata" || name == "search_music_metadata"
}

func nextMusicRead(err error, now time.Time, attempts int) time.Time {
	if attempts >= len(musicReadDelays) || errors.Is(err, context.Canceled) {
		return time.Time{}
	}
	var failure *tool.Error
	if !errors.As(err, &failure) || failure.SourceRetryAt == nil {
		return time.Time{}
	}
	when := now.Add(musicReadDelays[attempts]).UTC()
	if failure.SourceRetryAt.After(when) {
		return failure.SourceRetryAt.UTC()
	}
	return when
}

func pendingMusicRead(when time.Time) (string, json.RawMessage) {
	output, _ := json.Marshal(struct {
		Code    string    `json:"code"`
		Message string    `json:"message"`
		RetryAt time.Time `json:"retry_at"`
	}{musicReadPending, "这一步还没查完，后台会按原来的条件补查。请使用已查到的资料，不要据此确认或忽略匹配。", when})
	return musicReadPending, output
}

// StartMusicReadRetries 只在聊天注册表和数据库已装配时启用补查。后台读取使用自己的限速优先级。
func (r *Runner) StartMusicReadRetries(ctx context.Context, store *Store) {
	r.musicReadRetries = true
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for ctx.Err() == nil {
			found, err := r.retryNextMusicRead(ctx, store)
			if err != nil && ctx.Err() == nil {
				r.logger.WarnContext(ctx, "管家补查暂时中断", "event", "steward.music_retry.failed", "module", "steward", "error_code", "storage_failed")
			}
			if found && err == nil {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

func (r *Runner) retryNextMusicRead(ctx context.Context, store *Store) (bool, error) {
	job, err := store.claimMusicRead(ctx)
	if err != nil || job == nil {
		return false, err
	}
	var result ToolCallResult
	if len(job.ready) > 0 {
		if err := json.Unmarshal(job.ready, &result); err != nil {
			return true, err
		}
	} else {
		result, err = r.retryMusicRead(ctx, store, job)
	}
	if ctx.Err() != nil || err != nil {
		// 正常停机当即交还租约。进程被直接终止时，到期后由下个进程接手。
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalizeTimeout)
		defer cancel()
		return true, errors.Join(err, store.releaseMusicRead(cleanup, job))
	}
	return true, store.publishMusicRead(ctx, job, result)
}

func (r *Runner) retryMusicRead(ctx context.Context, store *Store, job *musicReadJob) (ToolCallResult, error) {
	failed := func(code string, output json.RawMessage) ToolCallResult {
		return ToolCallResult{Status: "failed", Output: output, ErrorCode: &code}
	}
	exhausted := func() ToolCallResult {
		return failed(musicReadFailed, errorOutput(musicReadFailed, "后台多次补查仍未收到完整资料。这一步还没查完，可以重新查询。"))
	}
	if !isMusicRead(job.tool) || job.attempts > len(musicReadDelays) {
		return exhausted(), nil
	}
	job.caller.RetryPermit = func(ctx context.Context) error { return store.musicReadPermit(ctx, job) }
	// 覆盖许可排队与一次公开资料读取，同时短于领取时的租期。
	attemptCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	err := job.caller.RetryPermit(attemptCtx)
	var data tool.Result
	if err == nil {
		data, err = r.registry.Invoke(attemptCtx, job.caller, job.tool, job.input)
	}
	if err == nil {
		output, truncated := recoveredMusicOutput(data)
		return ToolCallResult{Status: "succeeded", Output: output, Truncated: truncated}, nil
	}
	if databaseUnavailable(err) {
		return ToolCallResult{}, err
	}
	if attemptCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
		err = &tool.Error{Code: "source_unavailable", SourceRetryAt: new(time.Time)}
	}
	until := nextMusicRead(err, time.Now(), job.attempts)
	var localLimit *tool.Error
	waitedForQuota := errors.As(err, &localLimit) && localLimit.QuotaResetsAt != nil
	if waitedForQuota {
		until = localLimit.QuotaResetsAt.UTC()
	}
	if !until.IsZero() {
		code, output := pendingMusicRead(until)
		res := failed(code, output)
		res.RetryAt = &until
		res.WaitedForQuota = waitedForQuota
		return res, nil
	}
	// 保留不存在、无权等确切回复的原有含义。网络尝试用尽仍属于未核实。
	if !nextMusicRead(err, time.Now(), 0).IsZero() {
		return exhausted(), nil
	}
	code, output := toolFailure(err)
	return failed(code, output), nil
}

func recoveredMusicOutput(data tool.Result) (json.RawMessage, bool) {
	if !data.Truncated {
		var fields map[string]json.RawMessage
		if json.Unmarshal(data.Output, &fields) == nil && fields != nil {
			fields["retried"] = json.RawMessage("true")
			wrapped, _ := json.Marshal(fields)
			data = tool.BoundResult(wrapped, data.Untrusted)
			if !data.Truncated {
				return data.Output, false
			}
		}
	}
	// 注册表返回的是已限长的 JSON 字符串。为说明字段预留空间，同时保留截断与来源标记。
	const extra = len(`{"retried":true,"preview":}`)
	var preview string
	_ = json.Unmarshal(data.Output, &preview)
	if over := len(data.Output) + extra - tool.DefaultMaxOutputBytes; over > 0 {
		preview = strings.ToValidUTF8(preview[:max(0, len(preview)-over)], "")
	}
	output, _ := json.Marshal(struct {
		Retried bool   `json:"retried"`
		Preview string `json:"preview"`
	}{true, preview})
	return output, true
}
