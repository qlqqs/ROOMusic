package program

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

// 单项失败分三种：来源暂停或未恢复，等来源，不算这一项失败；这一项自己的问题，计次退避；
// 其余由 queueHandles 列出，结束整轮或沿用队列的既有分支。五个科目共用本文件的判断。

const (
	queryFailureLimit   = 3
	queryErrorInterval  = 24 * time.Hour
	sourceFaultInterval = 10 * time.Minute
)

// itemRetry 是封面、歌词、专辑介绍和艺人资料工作行里 result.retry 的内容。
// 识别的 matchRetry 与插件的 pluginRetry 用同名字段。
type itemRetry struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Reason string `json:"reason"`
	// FailedAt 是本项的请求最近一次失败的时间，Since 是这一轮第一次失败的时间。碰上已有的暂停窗口时两者都不变。
	FailedAt *time.Time `json:"failed_at,omitempty"`
	Since    *time.Time `json:"since,omitempty"`
}

// providerFailure 给没有来源信息的错误补上是哪个来源。
type providerFailure struct {
	source string
	err    error
}

func (e *providerFailure) Error() string { return e.source + ": " + e.err.Error() }
func (e *providerFailure) Unwrap() error { return e.err }

// queueHandles 列出不归到单项的错误：上下文取消、整理停用或暂停、正在扫描要结束整轮；
// 来源已停用、输入已变化、等待重试或声纹、可重试的数据库冲突由队列按原有分支处理。
func queueHandles(ctx context.Context, err error) bool {
	switch failureCode(err) {
	case "curation_disabled", "curation_paused", "scan_running", "source_disabled", "not_found":
		return true
	}
	return ctx.Err() != nil || errors.Is(err, errReleaseChanged) || errors.Is(err, errAlbumWaiting) ||
		errors.Is(err, errWaitingForPrints) || errors.Is(err, errQueueUnchanged) || retrySnapshot(err)
}

// errRequestFailed 表示来源经核对正常，只有本项的请求失败。
var errRequestFailed = errors.New("request_failed")

// ownFault 返回上一次已经算到本项头上的来源，没有时为空。
func ownFault(kind, source string) string {
	if kind == "album" {
		return source
	}
	return ""
}

func savedOwnFault(state curation.WorkState) string {
	var saved struct {
		Retry itemRetry `json:"retry"`
	}
	_ = json.Unmarshal(state.Result, &saved)
	return ownFault(saved.Retry.Kind, saved.Retry.Source)
}

// itemAtFault 判断一次来源暂停该不该算本项的问题：本项的请求刚让来源不可用时，把来源最近一次成功的请求再发一次，
// 成功就算本项的。启动以来没有可核对的请求时，上次已经在这个来源上算过本项的（own）接着算。
// 限流和碰上别的请求引起的暂停从不算本项，也不核对。核对会联网，不能在持锁或事务里调用。
func (w *Worker) itemAtFault(ctx context.Context, pause *sources.QueuePause, own string) (bool, error) {
	if !pause.Caused || pause.Reason != "source_unavailable" {
		return false, nil
	}
	a := currentAttempt(ctx)
	if a != nil && a.sourceDown[pause.Source].Equal(pause.RetryAt) {
		return false, nil
	}
	works, known := w.policy.Works(sources.WithBackground(ctx, func(ctx context.Context) error {
		return w.sources.Check(ctx, pause.Source)
	}), pause.Source)
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if works || !known && own == pause.Source {
		return true, nil
	}
	if a != nil {
		if a.sourceDown == nil {
			a.sourceDown = make(map[string]time.Time)
		}
		a.sourceDown[pause.Source] = pause.RetryAt
	}
	return false, nil
}

// failureTimes 更新一轮失败的两个时间。caused 为假表示只是碰上别的请求引起的暂停。
func failureTimes(failed, since *time.Time, caused bool, now time.Time) (*time.Time, *time.Time) {
	if !caused {
		return failed, since
	}
	if since == nil {
		since = &now
	}
	return &now, since
}

// queryRetry 排定识别第 count 次自身失败后的重试：前两次从 first 起倍增，第三次起记为查询出错，每 24 小时自动再试一次。
func queryRetry(count int, first time.Duration, now time.Time) (status string, next time.Time) {
	if count >= queryFailureLimit {
		return "query_error", now.Add(queryErrorInterval)
	}
	return "try_later", now.Add(first << (count - 1))
}

// outageRetry 排定识别碰上来源暂停后的重试。已经查询出错、每天自动再试的仍停在查询出错，不拿它反复试探来源，
// 来源恢复后再查；其余的等来源恢复。requested 表示这次查询是管理员或全库重做要求的，不算每天的自动重试。
func outageRetry(count int, requested bool, resume, now time.Time) (status string, next time.Time) {
	if count >= queryFailureLimit && !requested {
		return "query_error", now.Add(queryErrorInterval)
	}
	return "try_later", resume
}

// itemFailureReason 是算到本项头上的失败原因，不属于请求和响应的归为内部错误，例如写入冲突。
func itemFailureReason(err error) string {
	switch {
	case errors.Is(err, errRequestFailed):
		return "request_failed"
	case errors.Is(err, sources.ErrInvalidResponse), failureCode(err) == "invalid_input":
		return "invalid_response"
	}
	return "internal_error"
}

func (w *Worker) logItemFailure(ctx context.Context, item queueItem, source, reason string, err error) {
	w.logger.WarnContext(ctx, "整理单项处理失败，稍后重试", "event", "curation.program.item_failed", "module", "curation",
		"subject", item.Subject, "target_id", item.TargetID, "release_id", item.ReleaseID, "source", source, "reason", reason, "error", err)
}

// planMediaRetry 把一次媒体失败写进工作状态：来源的问题等来源恢复，自己的问题按 10 分钟起倍增、最长 24 小时退避。
// 算谁的由 mediaFailures.record 在失败当时判断，到这里仍是暂停的就是来源的问题。
// 代次不推进，重试时已写入的资料按原幂等键直接回放。返回正在等待的来源，本项自己退避时为空。
func (w *Worker) planMediaRetry(ctx context.Context, item queueItem, state *curation.WorkState, source string, failure error) (string, error) {
	var prior struct {
		Retry itemRetry `json:"retry"`
	}
	result := map[string]json.RawMessage{}
	if len(state.Result) > 0 {
		if err := errors.Join(json.Unmarshal(state.Result, &prior), json.Unmarshal(state.Result, &result)); err != nil {
			return "", err
		}
	}
	now := w.opts.Now().UTC()
	retry := itemRetry{Kind: "album", Source: source}
	var named *providerFailure
	if errors.As(failure, &named) {
		retry.Source = named.source
	}
	var waiting string
	var pause *sources.QueuePause
	var next time.Time
	if errors.As(failure, &pause) {
		waiting = pause.Source
		retry.Kind, retry.Source, retry.Reason = "source", pause.Source, pause.Reason
		retry.FailedAt, retry.Since = failureTimes(prior.Retry.FailedAt, prior.Retry.Since, pause.Caused, now)
		next = pause.RetryAt
	} else {
		retry.Reason = itemFailureReason(failure)
		retry.FailedAt, retry.Since = failureTimes(nil, prior.Retry.Since, true, now)
		next = now.Add(mediaRetryDelay(state.RetryCount))
		state.RetryCount++
		w.logItemFailure(ctx, item, retry.Source, retry.Reason, failure)
	}
	result["retry"] = jsonValue(retry)
	state.Status, state.NextAttemptAt, state.Result = "try_later", &next, jsonValue(result)
	return waiting, nil
}

func mediaRetryDelay(previous int) time.Duration {
	return min(24*time.Hour, 10*time.Minute<<min(previous, 8))
}

// deferMedia 保存封面、歌词或专辑介绍的等待。摘要按写入后的最新证据登记，已取到的资料不会让本项再次入队。
func (w *Worker) deferMedia(ctx context.Context, e *catalog.CurationEvidence, state curation.WorkState, states pageStates, source string, failure error) error {
	waiting, err := w.planMediaRetry(ctx, queueItem{Subject: state.Subject, TargetID: state.TargetID, ReleaseID: e.ID}, &state, source, failure)
	if err != nil {
		return err
	}
	if err := w.ready(ctx); err != nil {
		return err
	}
	if err := w.saveConclusion(ctx, e, state, outcome{status: state.Status}, states, ""); err != nil {
		return err
	}
	if err := w.alignWait(ctx, state, waiting); err != nil {
		return err
	}
	return errAlbumWaiting
}

// deferArtist 与 deferMedia 相同，艺人的摘要在保存时重读。
func (w *Worker) deferArtist(ctx context.Context, id string, p artistProviders, state curation.WorkState, failure error) error {
	waiting, err := w.planMediaRetry(ctx, queueItem{Subject: state.Subject, TargetID: id}, &state, "", failure)
	if err != nil {
		return err
	}
	if err := w.ready(ctx); err != nil {
		return err
	}
	page, err := artistMediaPage(ctx, w.db, `SELECT $1::uuid`, id)
	if err != nil {
		return err
	}
	if len(page) != 1 {
		return errReleaseChanged
	}
	state.InputDigest = digest([]any{page[0], p.digest})
	if err := curation.SaveWorkState(ctx, w.db, state); err != nil {
		return err
	}
	if err := w.alignWait(ctx, state, waiting); err != nil {
		return err
	}
	return errAlbumWaiting
}

// alignWait 让刚保存的等待跟上来源现在的状态：提交期间来源可能已恢复，也可能进入了新的暂停窗口。
// 停在查询出错的只等来源恢复，不跟着窗口走。source 为空表示这一项不在等来源。
func (w *Worker) alignWait(ctx context.Context, state curation.WorkState, source string) error {
	if source == "" || state.Status == "query_error" && w.policy.HasFailure(source) {
		return nil
	}
	next := *state.NextAttemptAt
	if pause := w.policy.Pause(source); pause != nil {
		next = pause.RetryAt
	} else if now := w.opts.Now(); now.Before(next) {
		next = now
	}
	if next.Equal(*state.NextAttemptAt) {
		return nil
	}
	_, err := w.db.ExecContext(ctx, `UPDATE curation_work_states SET next_attempt_at=$1 WHERE subject=$2 AND target_id=$3
 AND status=$4 AND generation=$5 AND result->'retry'->>'source'=$6 AND next_attempt_at=$7`,
		next, state.Subject, state.TargetID, state.Status, state.Generation, source, state.NextAttemptAt)
	return err
}

// dropIdleRetry 结束已经不需要处理的到期等待，例如资料已经补齐或艺人还在等识别。
// 清空摘要后由投影重新判断要不要入队；留着不动会让队列反复领取同一项。
func (w *Worker) dropIdleRetry(ctx context.Context, item queueItem) (bool, error) {
	if item.Subject != "artwork" && item.Subject != "lyrics" && item.Subject != "album_description" && item.Subject != "artist_media" {
		return false, nil
	}
	res, err := w.db.ExecContext(ctx, `UPDATE curation_work_states SET status='done',input_digest='',next_attempt_at=NULL,retry_count=0,
 result=result-'retry',updated_at=now() WHERE subject=$1 AND target_id=$2 AND status='try_later' AND next_attempt_at<=$3`, item.Subject, item.TargetID, w.opts.Now())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// deferredBackfill 是已匹配发行的一次补写延后。补写不能改发行的结论，所以只记在内存里，重启后重新试一次。
type deferredBackfill struct {
	itemRetry
	failures int
	next     time.Time
}

func (b deferredBackfill) waiting(w *Worker, now time.Time) bool {
	if b.Kind == "source" {
		return w.policy.HasFailure(b.Source)
	}
	return now.Before(b.next)
}

func (w *Worker) backfill(id string) deferredBackfill {
	w.backfillMu.Lock()
	defer w.backfillMu.Unlock()
	return w.backfills[id]
}

// deferBackfill 记下一次补写的结果。需要延后时返回 errAlbumWaiting，由队列先处理其他发行。
// 补写期间全部延后被清空过的（手动重查、扫描结束）不再记，下一轮就能重新领取。
func (w *Worker) deferBackfill(ctx context.Context, item queueItem, failure error) error {
	if failure == nil {
		w.forgetBackfills(item.TargetID)
		return nil
	}
	if queueHandles(ctx, failure) {
		return failure
	}
	const source = "musicbrainz"
	b := w.backfill(item.TargetID)
	now := w.opts.Now()
	var pause *sources.QueuePause
	if errors.As(sourceFailure(ctx, source, failure), &pause) {
		fault, err := w.itemAtFault(ctx, pause, ownFault(b.Kind, b.Source))
		if err != nil {
			return err
		}
		if fault {
			pause, failure = nil, errRequestFailed
		}
	}
	if pause != nil {
		b.Kind, b.Source, b.Reason, b.next = "source", pause.Source, pause.Reason, pause.RetryAt
		b.FailedAt, b.Since = failureTimes(b.FailedAt, b.Since, pause.Caused, now)
	} else {
		b.Kind, b.Source, b.Reason, b.next = "album", source, itemFailureReason(failure), now.Add(mediaRetryDelay(b.failures))
		b.FailedAt, b.Since = failureTimes(nil, b.Since, true, now)
		b.failures++
		w.logItemFailure(ctx, item, b.Source, b.Reason, failure)
	}
	attempt := currentAttempt(ctx)
	w.backfillMu.Lock()
	defer w.backfillMu.Unlock()
	if attempt.backfillClears == w.backfillClears {
		w.backfills[item.TargetID] = b
	}
	return errAlbumWaiting
}

// heldBackfills 列出现在还不该再试的补写。
func (w *Worker) heldBackfills() []string {
	w.backfillMu.Lock()
	defer w.backfillMu.Unlock()
	now := w.opts.Now()
	ids := []string{}
	for id, b := range w.backfills {
		if b.waiting(w, now) {
			ids = append(ids, id)
		}
	}
	return ids
}

// oldestBackfill 取等待该来源的补写里最久没试过的一项，没有自己失败过的在前。
func (w *Worker) oldestBackfill(source string) (string, bool) {
	w.backfillMu.Lock()
	defer w.backfillMu.Unlock()
	var oldest string
	var at time.Time
	for id, b := range w.backfills {
		if b.Kind != "source" || b.Source != source {
			continue
		}
		var failed time.Time
		if b.FailedAt != nil {
			failed = *b.FailedAt
		}
		if oldest == "" || failed.Before(at) || failed.Equal(at) && id < oldest {
			oldest, at = id, failed
		}
	}
	return oldest, oldest != ""
}

// forgetBackfills 清掉指定发行的延后，不带参数时清空全部。
func (w *Worker) forgetBackfills(ids ...string) {
	w.backfillMu.Lock()
	defer w.backfillMu.Unlock()
	if len(ids) == 0 {
		clear(w.backfills)
		w.backfillClears++
	}
	for _, id := range ids {
		delete(w.backfills, id)
	}
}

// nextBackfill 返回最早可以再试的补写，供进度和等待时间使用。
func (w *Worker) nextBackfill() (deferredBackfill, bool) {
	w.backfillMu.Lock()
	defer w.backfillMu.Unlock()
	now := w.opts.Now()
	var first deferredBackfill
	found := false
	for _, b := range w.backfills {
		if b.waiting(w, now) && (!found || b.next.Before(first.next)) {
			first, found = b, true
		}
	}
	return first, found
}
