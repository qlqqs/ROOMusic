package program

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

var subjects = curation.ProgramQueueSubjects[:]
var errAlbumWaiting = errors.New("等待专辑重试")
var errQueueUnchanged = errors.New("本轮无需写入")

var errWaitingForPrints = errors.New("等待抽样曲目的声纹")

type queueAttempt struct {
	item   queueItem
	worker *Worker
	// ownFault 是资料科目上次已经算到本项头上的来源。
	ownFault string
	// sourceDown 记本次已经核对过、确认是来源问题的暂停，同一个窗口不再核对。
	sourceDown map[string]time.Time
	// backfillClears 是开始处理时补写延后清空过的次数。
	backfillClears int
}

type attemptKey struct{}

func currentAttempt(ctx context.Context) *queueAttempt {
	a, _ := ctx.Value(attemptKey{}).(*queueAttempt)
	return a
}

func (w *Worker) projectionMarker(ctx context.Context, now time.Time) (curation.ProgramChanges, error) {
	return curation.LoadProgramProjectionChanges(ctx, w.db)
}

// 每轮投影与派工共用一次就绪检查和识别来源读取。
func (w *Worker) startProjectionRound(ctx context.Context) (context.Context, error) {
	if err := w.ready(ctx); err != nil {
		return nil, err
	}
	plugins, err := w.identificationSources(ctx)
	if err != nil {
		return nil, err
	}
	return context.WithValue(ctx, projectionRoundKey{}, plugins), nil
}

func (w *Worker) refreshChanged(ctx context.Context) error {
	round, err := w.startProjectionRound(ctx)
	if err != nil {
		return err
	}
	return w.refreshChangedInRound(round)
}

// 已提交的页保留游标；在领取前重新比对盘点期间的变化。扫描、用户与管家的写入和新增的忽略记录只投影
// 受影响的发行，首次、巡检和其余变化整轮投影。
func (w *Worker) refreshChangedInRound(ctx context.Context) error {
	w.projectionMu.Lock()
	defer w.projectionMu.Unlock()
	for {
		now := w.opts.Now()
		marker, err := w.projectionMarker(ctx, now)
		if err != nil {
			return err
		}
		full := w.marker == nil || now.Sub(w.lastFullProjection) >= w.opts.FullPassInterval
		var previous curation.ProgramChanges
		if w.marker != nil {
			previous = *w.marker
			if marker.ManualRequest.Time.After(previous.ManualRequest.Time) {
				requested, err := curation.ManualRequestTargets(ctx, w.db, previous.ManualRequest)
				if err != nil {
					return err
				}
				w.touchCandidates(requested...)
				w.releaseBackfills()
				w.requeueCandidates()
			}
			w.marker.ManualRequest = marker.ManualRequest
			rest := previous
			rest.ManualRequest, rest.Scan, rest.OtherOperation = marker.ManualRequest, marker.Scan, marker.OtherOperation
			rest.Suppression, rest.Suppressions = marker.Suppression, marker.Suppressions
			full = full || rest != marker
		}
		scan := previous.Scan != marker.Scan
		if scan {
			w.releaseBackfills()
		}
		if !full && scan {
			err = w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM scan_runs
 WHERE finished_at>coalesce($1,'-infinity'::timestamptz) AND finished_at<=$2 AND (
 (feedback_version=1 AND coalesce(report_state,'unavailable') NOT IN ('ready','partial'))
 OR EXISTS (SELECT FROM curation_redo_runs redo WHERE redo.scan_id=scan_runs.id AND redo.mode='redo_settled')))`, previous.Scan, marker.Scan).Scan(&full)
			if err != nil {
				return err
			}
		}
		suppressed := previous.Suppression != marker.Suppression || previous.Suppressions != marker.Suppressions
		// 忽略记录多与操作同一事务写下。操作提交得晚时标记不变，要靠忽略记录的条数变化一起读到。
		written := suppressed || previous.OtherOperation != marker.OtherOperation
		var recent []string
		if written {
			since := previous.OtherOperation
			if full {
				// 整轮投影覆盖全部已提交的写入，只需记下之后读取时会重叠的一段。
				since = marker.OtherOperation
			}
			recent, err = curation.ProjectionOperations(ctx, w.db, since)
			if err != nil {
				return err
			}
		}
		var suppressions curation.SuppressionWindow
		if suppressed {
			since := previous.Suppression
			if full || marker.Suppression.Time.Before(since.Time) {
				// 删掉最新一条后，下次从更早的时间读起，那一段也要记下。
				since = marker.Suppression
			}
			suppressions, err = curation.ProjectionSuppressions(ctx, w.db, since)
			if err != nil {
				return err
			}
			// 读标记之后可能又有新增，下次从实际计入的条数算起。
			marker.Suppression, marker.Suppressions = suppressions.Latest, suppressions.Total
		}
		var freshSuppressions []string
		if !full && suppressed {
			var mismatch string
			freshSuppressions, mismatch = addedSuppressions(suppressions, previous.Suppressions, w.projectedSuppressions)
			if mismatch != "" {
				full = true
				w.logger.InfoContext(ctx, "忽略记录不只是新增，改为整轮投影", "event", "curation.program.full_projection", "module", "curation",
					"reason", mismatch)
			}
		}
		var operated curation.OperationProjection
		if !full && written {
			operated, err = curation.LoadOperationProjection(ctx, w.db, unprojected(recent, w.projectedOperations), freshSuppressions)
			if err != nil {
				return err
			}
			if operated.Unmapped != "" {
				full = true
				w.logger.InfoContext(ctx, "写入的目标找不到所属发行，改为整轮投影", "event", "curation.program.full_projection", "module", "curation",
					"reason", "unmapped_target", "target_type", operated.Unmapped)
			}
		}
		var confirmed []string
		if !full {
			confirmed, err = w.confirmedReleases(ctx)
			if err != nil {
				return err
			}
		}
		corrected := append(w.writer.TakeReleaseProjection(), confirmed...)
		if !full && !scan && !written && len(corrected) == 0 {
			return nil
		}
		if full {
			err = w.refreshQueueProjection(ctx)
		} else {
			w.touchArtists(operated.Artists)
			err = w.refreshChangedReleases(ctx, previous.Scan, marker.Scan, slices.Concat(corrected, operated.Releases))
		}
		if err != nil {
			w.writer.QueueReleaseProjection(corrected)
			return err
		}
		w.projected = now
		if full {
			w.lastFullProjection = now
		}
		if written {
			w.projectedOperations = idSet(recent)
		}
		if suppressed {
			w.projectedSuppressions = idSet(suppressions.IDs)
		}
		w.marker = &marker
	}
}

// refreshLocal 登记变化后马上复核受影响的旧修正，不等识别队列走完；没核对过的修正不能领取，也不显示。
func (w *Worker) refreshLocal(ctx context.Context) error {
	if err := w.refreshChangedInRound(ctx); err != nil {
		return err
	}
	if err := retryProjection(ctx, w.writer.ReverifyCorrections); err != nil {
		return err
	}
	changed := w.writer.TakeReleaseProjection()
	if len(changed) == 0 {
		return nil
	}
	w.writer.QueueReleaseProjection(changed)
	return w.refreshChangedInRound(ctx)
}

func (w *Worker) refreshLocalScopeKeys(ctx context.Context) error {
	for ctx.Err() == nil {
		count, err := curation.RefreshLocalScopeKeyPage(ctx, w.db)
		if err != nil || count < curation.LocalScopeKeyPageSize {
			return err
		}
	}
	return ctx.Err()
}

func (w *Worker) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := curation.EnsureLocalScopeKeyVersion(ctx, w.db); err != nil {
			w.rest(ctx, err)
			continue
		}
		if err := w.writer.CloseOpenBatches(ctx, "program"); err != nil {
			w.rest(ctx, err)
			continue
		}
		if err := w.restorePauses(ctx); err != nil {
			w.rest(ctx, err)
			continue
		}
		break
	}
	var nameCursor string
	var nextNamePass time.Time
	for ctx.Err() == nil {
		err := w.refreshLocalScopeKeys(ctx)
		if err == nil {
			err = w.recoverRejudgements(ctx)
		}
		if err == nil {
			err = w.ready(ctx)
		}
		if err == nil && w.opts.ConfirmScan != nil {
			err = w.opts.ConfirmScan(ctx)
		}
		if err == nil {
			err = w.refreshChanged(ctx)
		}
		if err == nil {
			// 取项前还会复核；这里先做一遍，名字错字复核才能排在修正复核之后。
			err = w.writer.ReverifyCorrections(ctx)
		}
		if err == nil {
			err = w.writer.ReverifyNameTypos(ctx)
		}
		if err == nil {
			w.setState("running")
			err = w.drainQueues(ctx, subjects)
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = w.closeInactiveArtistItems(ctx, func() error { return w.ready(ctx) })
		}
		if err == nil {
			err = w.writer.AdvanceReleaseMergeQueues(ctx, resourceRuleVersion)
		}
		if err == nil && w.opts.RefreshMatchNames != nil && !w.opts.Now().Before(nextNamePass) {
			var finished bool
			nameCursor, finished, err = w.backfillMatchNames(ctx, nameCursor)
			if finished {
				nameCursor = ""
				nextNamePass = w.opts.Now().Add(w.opts.FullPassInterval)
			}
		}
		if closeErr := w.closeBatch(ctx); closeErr != nil {
			err = closeErr
		}
		if err != nil {
			w.rest(ctx, err)
			continue
		}
		w.mu.Lock()
		if w.lastPass.IsZero() || w.projected.After(w.lastPass) || w.lastCompletion.After(w.lastPass) {
			w.lastPass = w.opts.Now()
		}
		w.state = "idle"
		w.mu.Unlock()
		delay, err := w.nextDelay(ctx)
		if err != nil {
			w.rest(ctx, err)
			continue
		}
		w.wait(ctx, delay)
	}
}

type queueResult struct {
	item queueItem
	err  error
}

func (w *Worker) drainQueues(parent context.Context, kinds []string) error {
	ctx, cancel := context.WithCancel(parent)
	var workers sync.WaitGroup
	defer func() { cancel(); workers.Wait() }()
	results := make(chan queueResult, len(kinds))
	busy := make(map[string]bool)
	parked := make(map[string]bool)
	// 每个未恢复的来源同一时刻只由一个科目试探。
	probing := make(map[string]string)
	var lastUnrecovered, lastExpired []string
	nextPoll := time.Now().Add(w.opts.PollInterval)
	poll := time.NewTimer(w.opts.PollInterval)
	defer poll.Stop()
	w.forgetEmptyQueues(subjects...)
	for {
		round, err := w.startProjectionRound(ctx)
		if err != nil {
			return err
		}
		if err := w.refreshLocal(round); err != nil {
			return err
		}
		paused, err := w.pausedQueues(ctx)
		if err != nil {
			return err
		}
		if ids := w.policy.RecoveredSources(); len(ids) > 0 {
			clear(w.candidates)
			if err := w.wakeSourceWaits(ctx, ids); err != nil {
				return err
			}
		}
		unrecovered, expired := w.policy.Unrecovered()
		if !slices.Equal(unrecovered, lastUnrecovered) || !slices.Equal(expired, lastExpired) {
			// 来源断开、恢复或窗口到期会改变各科目能取的项，例如 MusicBrainz 断开时先放行插件识别。
			w.forgetEmptyQueues(subjects...)
			lastUnrecovered, lastExpired = unrecovered, expired
		}
		for _, subject := range kinds {
			cached, checked := w.candidates[subject]
			if busy[subject] || parked[subject] || checked && cached == nil {
				continue
			}
			var item queueItem
			var found bool
			var err error
			// 识别有不联网也能完成的工作，来源全部暂停时仍照常领取。
			if subject == "release" || paused[subject] == nil {
				item, found, err = w.nextQueueItem(ctx, subject)
			}
			for _, source := range expired {
				if err != nil || found {
					break
				}
				if probing[source] != "" {
					continue
				}
				if item, found, err = w.probeItem(ctx, subject, source); found {
					probing[source] = subject
				}
			}
			if err != nil {
				return err
			}
			if !found {
				w.candidates[subject] = nil
				continue
			}
			busy[subject] = true
			w.touchCandidates(item.ReleaseID, item.TargetID)
			w.setQueueState(subject, "running", "")
			workers.Add(1)
			go func() {
				defer workers.Done()
				err := w.processQueueItem(round, item)
				results <- queueResult{item, err}
			}()
		}
		if len(busy) == 0 {
			return w.refreshPendingArtists(ctx)
		}
		delay, err := w.nextDelay(ctx)
		if err != nil {
			return err
		}
		poll.Reset(min(time.Until(nextPoll), delay))
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-w.policy.Changes():
			w.forgetEmptyQueues(subjects...)
			continue
		case <-poll.C:
			w.forgetEmptyQueues(subjects...)
			if time.Now().Before(nextPoll) {
				continue
			}
			nextPoll = time.Now().Add(w.opts.PollInterval)
			clear(parked)
			if w.opts.ConfirmScan != nil {
				if err := w.opts.ConfirmScan(ctx); err != nil {
					return err
				}
			}
		case result := <-results:
			item, err := result.item, result.err
			delete(busy, item.Subject)
			w.touchCandidates(item.ReleaseID, item.TargetID)
			for source, subject := range probing {
				if subject == item.Subject {
					// 试探可能没有真正访问来源，让其他科目也能接着试。
					delete(probing, source)
					w.forgetEmptyQueues(subjects...)
				}
			}
			// 新生成的依赖可以唤醒先前为空的科目，已有候选页继续按序消费。
			switch item.Subject {
			case "release", "plugin_release":
				w.forgetEmptyQueues(subjects...)
			case "fingerprint", "artist_media", "album_description":
				w.forgetEmptyQueues("release")
			case "lyrics", "artwork":
				w.forgetEmptyQueues("release", "fingerprint")
			}
			switch {
			case failureCode(err) == "source_disabled" || failureCode(err) == "not_found":
				parked[item.Subject] = true
				w.setQueueState(item.Subject, "paused", "source_disabled")
			case errors.Is(err, errAlbumWaiting), errors.Is(err, errWaitingForPrints):
				// 等的是什么、等到什么时候由 QueueProgress 从库里和来源状态读。
				w.setQueueState(item.Subject, "idle", "")
			case errors.Is(err, errQueueUnchanged):
				if err = w.acknowledgeQueueItem(ctx, item); err != nil {
					return err
				}
				dropped, err := w.dropIdleRetry(ctx, item)
				if err != nil {
					return err
				}
				if dropped {
					if err = w.refreshItem(round, item); err != nil {
						return err
					}
				}
				w.setQueueState(item.Subject, "idle", "")
			case errors.Is(err, errReleaseChanged) || retrySnapshot(err):
				w.setQueueState(item.Subject, "idle", "")
				if err = w.refreshItem(round, item); err != nil {
					return err
				}
			case err != nil:
				return err
			default:
				if err = w.acknowledgeQueueItem(ctx, item); err != nil {
					return err
				}
				if err = w.refreshItem(round, item); err != nil {
					return err
				}
				w.recordQueueEvent(item.Subject, false)
				w.setQueueState(item.Subject, "idle", "")
			}
		}
	}
}

func (w *Worker) forgetEmptyQueues(kinds ...string) {
	for _, kind := range kinds {
		if w.candidates[kind] == nil {
			delete(w.candidates, kind)
		}
	}
}

func (w *Worker) refreshItem(ctx context.Context, item queueItem) error {
	for {
		var err error
		switch item.Subject {
		case "artist_media":
			err = w.refreshArtistQueue(ctx, item.TargetID)
		case "fingerprint":
			return nil
		case "lyrics", "artwork", "album_description":
			err = w.refreshRelease(ctx, item.ReleaseID, true)
		case "plugin_release":
			err = w.refreshPluginRelease(ctx, item.ReleaseID)
		default:
			err = w.refreshReleaseQueue(ctx, item.ReleaseID)
		}
		if !retrySnapshot(err) {
			return err
		}
	}
}

func (w *Worker) processQueueItem(ctx context.Context, item queueItem) error {
	w.backfillMu.Lock()
	a := &queueAttempt{item: item, worker: w, backfillClears: w.backfillClears}
	w.backfillMu.Unlock()
	ctx = context.WithValue(ctx, attemptKey{}, a)
	priority := sources.QueueNormal
	if item.Subject == "release" || item.Subject == "fingerprint" || item.Subject == "plugin_release" {
		ctx = sources.WithIdentification(ctx)
		if item.Rank >= 4 {
			priority = sources.QueueLocalComplete
		}
	} else if item.Subject == "artist_media" || item.Subject == "album_description" {
		priority = sources.QueueArtistMedia
	}
	ctx = w.policy.Context(ctx, priority, func(string) { w.recordQueueEvent(item.Subject, true) })
	if err := w.ready(ctx); err != nil {
		return err
	}
	if item.Subject == "fingerprint" {
		return w.computePrint(ctx, item)
	}
	if item.Subject == "artist_media" {
		rows, err := artistMediaPage(ctx, w.db, `SELECT $1::uuid`, item.TargetID)
		if err != nil || len(rows) == 0 {
			return err
		}
		providers, err := w.artistProviders(ctx)
		if err != nil {
			return err
		}
		states, err := curation.LoadWorkStates(ctx, w.db, item.Subject, []string{item.TargetID})
		if err != nil {
			return err
		}
		state := states[item.TargetID]
		a.ownFault = savedOwnFault(state)
		if err := w.processArtistMedia(ctx, rows[0], providers, state); err != nil {
			return err
		}
		return w.checkItemCompletion(ctx, item, state.UpdatedAt)
	}
	var entries map[string]catalog.CurationEvidence
	var err error
	if item.Subject == "lyrics" {
		entries, err = w.writer.LoadLyricsEvidence(ctx, item.ReleaseID, item.TargetID)
	} else {
		entries, err = w.writer.LoadCurationEvidence(ctx, []string{item.ReleaseID})
	}
	if err != nil {
		return err
	}
	e, visible := entries[item.ReleaseID]
	if !visible {
		return nil
	}
	if item.Subject == "plugin_release" {
		return w.processPluginRelease(ctx, e)
	}
	var previous time.Time
	states := pageStates{}
	states.releases, err = curation.LoadWorkStates(ctx, w.db, "release", []string{item.ReleaseID})
	if err != nil {
		return err
	}
	if item.Subject == "release" {
		step, err := w.fingerprintStep(ctx)
		if err != nil {
			return err
		}
		states.fingerprintAvailable = step != nil
		claimed := states.releases[item.TargetID]
		if (item.Rank == 5 || claimed.RedoRequestedAt != nil) && (item.ManualRequestedAt == nil || claimed.ManualRequestedAt == nil || !claimed.ManualRequestedAt.Equal(*item.ManualRequestedAt)) {
			return errReleaseChanged
		}
		claimed.ManualRequestedAt = item.ManualRequestedAt
		states.releases[item.TargetID] = claimed
		previous = claimed.UpdatedAt
	} else {
		if item.Subject == "artwork" && !artworkGap(e) {
			return errQueueUnchanged
		}
		m, err := curation.LoadWorkStates(ctx, w.db, item.Subject, []string{item.TargetID})
		if err != nil {
			return err
		}
		previous = m[item.TargetID].UpdatedAt
		a.ownFault = savedOwnFault(m[item.TargetID])
		if item.Subject == "lyrics" {
			states.lyrics = m
		} else if item.Subject == "album_description" {
			states.descriptions = m
		} else {
			states.artworks = m
		}
	}
	if item.Subject == "lyrics" {
		eligible := false
		for _, track := range e.Tracks {
			if track.ID == item.TargetID {
				eligible = lyricsGap(track) || lyricsWithdrawal(track)
				break
			}
		}
		if !eligible {
			return errQueueUnchanged
		}
	}
	err = w.process(ctx, &e, item.Subject, item.TargetID, states)
	if err != nil {
		return err
	}
	if item.Subject == "release" {
		w.dropPrints(item.ReleaseID)
	}
	return w.checkItemCompletion(ctx, item, previous)
}

// wakeSourceWaits 让等这些来源的行全部到期，包括到期重试时碰上来源断开、仍停在查询出错的。
func (w *Worker) wakeSourceWaits(ctx context.Context, ids []string) error {
	now := w.opts.Now()
	if _, err := w.db.ExecContext(ctx, `UPDATE curation_work_states SET next_attempt_at=$1 WHERE status='try_later'
 AND result->'retry'->>'kind'='source' AND result->'retry'->>'source'=ANY($2::text[]) AND next_attempt_at>$1`, now, ids); err != nil {
		return err
	}
	_, err := w.db.ExecContext(ctx, `UPDATE curation_work_states SET next_attempt_at=$1 WHERE next_attempt_at>$1 AND (
 subject='release' AND status='query_error' AND result->'retry'->>'kind'='source' AND result->'retry'->>'source'=ANY($2::text[])
 OR subject='plugin_release' AND status IN ('query_error','conflict') AND EXISTS (SELECT FROM unnest($2::text[]) source(id)
 WHERE result->'plugins'->source.id->>'status'='query_error' AND result->'plugins'->source.id->'retry'->>'kind'='source'))`, now, ids)
	return err
}

// 保留真正失败的上游，媒体回退成功时不阻塞其它项。插件超时可能是上游慢，也可能只是本项的数据，与来源不可用走同一个判断。
func sourceFailure(ctx context.Context, id string, err error) error {
	a := currentAttempt(ctx)
	timeout := strings.HasPrefix(id, "plugin:") && errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
	if a == nil || !timeout && !curation.IsSourceUnavailable(err) {
		return err
	}
	var pause *sources.QueuePause
	if errors.As(err, &pause) {
		return pause
	}
	return a.worker.policy.Unavailable(ctx, id)
}

// 没有可执行的回填或待定项正被模型占用时，等下一次输入变化再盘点。
func (w *Worker) checkItemCompletion(ctx context.Context, item queueItem, previous time.Time) error {
	var changed bool
	err := w.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_work_states WHERE subject=$1 AND target_id=$2 AND updated_at<>$3)`, item.Subject, item.TargetID, previous).Scan(&changed)
	if err == nil && !changed {
		return errQueueUnchanged
	}
	return err
}

func retryProjection(ctx context.Context, project func(context.Context) error) error {
	for {
		err := project(ctx)
		if !retrySnapshot(err) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
}

func retrySnapshot(err error) bool {
	var dbErr interface{ SQLState() string }
	return errors.As(err, &dbErr) && (dbErr.SQLState() == "40001" || dbErr.SQLState() == "40P01")
}

func (w *Worker) restorePauses(ctx context.Context) error {
	rows, err := w.db.QueryContext(ctx, `SELECT DISTINCT ON (result->'retry'->>'source') result->'retry'->>'source', result->'retry'->>'reason', next_attempt_at
       FROM curation_work_states WHERE status='try_later' AND result->'retry'->>'kind'='source' AND next_attempt_at>$1
       ORDER BY result->'retry'->>'source',next_attempt_at DESC`, w.opts.Now())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var pause sources.QueuePause
		if err := rows.Scan(&pause.Source, &pause.Reason, &pause.RetryAt); err != nil {
			return err
		}
		w.policy.RestorePause(pause)
	}
	return rows.Err()
}
