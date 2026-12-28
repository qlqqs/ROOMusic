package program

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

var errPluginLimit = errors.New("插件识别请求已达上限")
var errPluginSourceChanged = errors.New("插件重查期间来源决定已变化")

type pluginRetry struct {
	Source string    `json:"source"`
	Step   string    `json:"step"`
	Reason string    `json:"reason"`
	Kind   string    `json:"kind"`
	At     time.Time `json:"retry_at"`
	// 含义与 itemRetry 相同。
	FailedAt *time.Time `json:"failed_at,omitempty"`
	Since    *time.Time `json:"since,omitempty"`
}
type pluginCursor struct {
	Failures  int                        `json:"failures,omitempty"`
	RecheckAt *time.Time                 `json:"recheck_at,omitempty"`
	Route     string                     `json:"route,omitempty"`
	Calls     int                        `json:"requests_used"`
	Status    string                     `json:"status,omitempty"`
	Cache     map[string]json.RawMessage `json:"cache,omitempty"`
	Retry     *pluginRetry               `json:"retry,omitempty"`
}
type pluginRun struct {
	FullRequery    *time.Time               `json:"full_requery,omitempty"`
	RequerySources map[string]string        `json:"requery_sources,omitempty"`
	RequeryError   string                   `json:"requery_error,omitempty"`
	Current        string                   `json:"current_plugin,omitempty"`
	Plugins        map[string]*pluginCursor `json:"plugins"`
	Retry          *pluginRetry             `json:"retry,omitempty"`
}

type pluginAttempt struct {
	offline bool
	fetched time.Time
	w       *Worker
	source  curation.SourceSettings
	finder  sources.AlbumFinder
	cursor  *pluginCursor
	run     *pluginRun
	state   curation.WorkState
}

func (a *pluginAttempt) save(ctx context.Context, status string, at *time.Time) error {
	result := *a.run
	if status != "pending" && status != "try_later" {
		result.FullRequery, result.RequerySources = nil, nil
	}
	r, err := a.w.db.ExecContext(ctx, `UPDATE curation_work_states SET status=$4,result=$5,next_attempt_at=$6,needs_work=($4='pending'),
 manual_requested_at=CASE WHEN $4 IN ('pending','try_later') OR $4='query_error' AND redo_requested_at IS NULL THEN manual_requested_at END,
 redo_requested_at=CASE WHEN $4 IN ('pending','try_later') THEN redo_requested_at END,updated_at=now()
 WHERE subject='plugin_release' AND target_id=$1 AND generation=$2 AND input_digest=$3 AND status NOT IN ('done','matched')
 AND redo_requested_at IS NOT DISTINCT FROM $7::timestamptz
 AND `+pluginWorkMatchGateSQL, a.state.TargetID, a.state.Generation, a.state.InputDigest, status, jsonValue(result), at, a.state.RedoRequestedAt)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return errReleaseChanged
	}
	return err
}

// earlier 决定整行按哪个插件的重试排期。本项自己的退避先于等来源：来源可能很久不恢复，不能把它一起拖住。
func (r pluginRetry) earlier(other pluginRetry) bool {
	if (r.Kind == "album") != (other.Kind == "album") {
		return r.Kind == "album"
	}
	return r.At.Before(other.At)
}

// awaitsSource 表示每天的自动重试碰上了来源断开：仍记查询出错，来源恢复后马上再查。
func (c pluginCursor) awaitsSource() bool {
	return c.Status == "query_error" && c.Retry != nil && c.Retry.Kind == "source"
}

// fail 把当前插件的一次失败记到它的游标上。等来源的不计次，其余按识别的规则计次。
func (a *pluginAttempt) fail(ctx context.Context, retry pluginRetry, caused bool, first time.Duration, failure error) {
	cur, now := a.cursor, a.w.opts.Now().UTC()
	var prior pluginRetry
	if cur.Retry != nil {
		prior = *cur.Retry
	}
	retry.Source, retry.Step = a.source.ID, cur.Route
	retry.FailedAt, retry.Since = failureTimes(prior.FailedAt, prior.Since, caused, now)
	cur.Status = "try_later"
	if retry.Kind == "source" && cur.Failures >= queryFailureLimit && a.state.ManualRequestedAt == nil && a.state.RedoRequestedAt == nil {
		cur.Status, retry.At = "query_error", now.Add(queryErrorInterval)
	}
	if retry.Kind == "album" {
		cur.Failures++
		cur.Status, retry.At = queryRetry(cur.Failures, first, now)
		a.w.logItemFailure(ctx, queueItem{Subject: "plugin_release", TargetID: a.state.TargetID, ReleaseID: a.state.TargetID}, retry.Source, retry.Reason, failure)
	}
	if cur.Status == "query_error" {
		at := retry.At
		cur.RecheckAt = &at
	}
	cur.Retry = &retry
}

// failInternal 记没有归类的错误，例如写入冲突。
func (a *pluginAttempt) failInternal(ctx context.Context, failure error) {
	a.fail(ctx, pluginRetry{Kind: "album", Reason: "internal_error"}, true, sources.SourceRetryDelay(0), failure)
}

// 重查分歧保留了原对应，普通投影要等它撤销后才能再次自动识别。
const settledPluginMatchSQL = `(m.status='matched' OR m.reason='requery_disagrees' AND EXISTS(
 SELECT FROM external_links l WHERE l.source=m.source AND (l.object_type='release' AND l.object_id=m.release_id
 OR l.object_type='track' AND EXISTS(SELECT FROM tracks t JOIN media md ON md.id=t.medium_id
 WHERE t.id=l.object_id AND md.release_id=m.release_id))))`

const noPluginMatchSQL = `NOT EXISTS(SELECT FROM curation_release_match_results m WHERE m.release_id=$1 AND m.source LIKE 'plugin:%' AND ` + settledPluginMatchSQL + `)`

const pluginWorkMatchGateSQL = `(` + noPluginMatchSQL + ` OR redo_requested_at IS NOT NULL AND result ? 'requery_sources')`

// 每次调用前记额度，完成后记响应；游标回放只读相同能力和参数的结果。
func pluginCall[T any](ctx context.Context, a *pluginAttempt, cap string, query any, call func() (T, error)) (T, error) {
	var result T
	key := cap + "/" + digest(query)
	if b, ok := a.cursor.Cache[key]; ok {
		err := json.Unmarshal(b, &result)
		return result, err
	}
	if a.cursor.Calls >= 8 {
		return result, errPluginLimit
	}
	if pause := a.w.policy.Pause(a.source.ID); pause != nil {
		return result, pause
	}
	a.cursor.Calls++
	if err := a.save(ctx, "pending", nil); err != nil {
		return result, err
	}
	result, err := call()
	if errors.Is(err, sources.ErrNotFound) {
		err = nil
	}
	if err != nil {
		return result, err
	}
	a.cursor.Cache[key] = jsonValue(result)
	return result, a.save(ctx, "pending", nil)
}
func (a *pluginAttempt) SearchAlbums(ctx context.Context, q sources.AlbumQuery) (sources.AlbumSearchResult, error) {
	return pluginCall(ctx, a, "album_search", q, func() (sources.AlbumSearchResult, error) { return a.finder.SearchAlbums(ctx, q) })
}
func (a *pluginAttempt) AlbumTracks(ctx context.Context, id, cursor string) (sources.AlbumTracksPage, error) {
	return pluginCall(ctx, a, "album_tracks", [2]string{id, cursor}, func() (sources.AlbumTracksPage, error) { return a.finder.AlbumTracks(ctx, id, cursor) })
}
func (a *pluginAttempt) searchTracks(ctx context.Context, q sources.TrackSearchQuery) (sources.TrackSearchResult, error) {
	return pluginCall(ctx, a, "track_search", q, func() (sources.TrackSearchResult, error) { return a.w.sources.SearchTracks(ctx, a.source.ID, q) })
}

type pluginSearchSnapshot struct {
	Name      string         `json:"source_name"`
	AlbumIDs  []string       `json:"album_ids,omitempty"`
	Identity  string         `json:"identity"`
	Version   string         `json:"plugin_sha256"`
	Rule      int            `json:"rule_version"`
	Status    string         `json:"status"`
	Conflicts []string       `json:"conflicts,omitempty"`
	Proof     pluginEvidence `json:"evidence"`
}

func pluginStatus(m MatchResult) string {
	switch m.Status {
	case "matched":
		return "matched"
	case "uncertain":
		return "conflict"
	default:
		return "unmatched"
	}
}

func (a *pluginAttempt) identify(ctx context.Context, original catalog.CurationEvidence) (pluginEvidence, MatchResult, error) {
	e := pluginLocalEvidence(original)
	a.fetched = a.w.opts.Now()
	a.offline = false
	var body []byte
	var fetched time.Time
	err := a.w.db.QueryRowContext(ctx, `SELECT body,fetched_at FROM external_snapshots WHERE source=$1 AND entity_type='identification' AND entity_id=$2 AND request='plugin_search'`, a.source.ID, e.ID).Scan(&body, &fetched)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return pluginEvidence{}, MatchResult{}, err
	}
	if err == nil {
		var old pluginSearchSnapshot
		if err = json.Unmarshal(body, &old); err != nil {
			return pluginEvidence{}, MatchResult{}, err
		}
		if (a.state.ManualRequestedAt == nil || !fetched.Before(*a.state.ManualRequestedAt)) && (old.Status == "unmatched" || old.Status == "conflict") && old.Identity == a.snapshotIdentity(original) && (old.Status != "unmatched" || a.w.opts.Now().Before(fetched.AddDate(0, 0, 90))) {
			if len(old.AlbumIDs) > 0 {
				var albums []byte
				err := a.w.db.QueryRowContext(ctx, `SELECT coalesce(jsonb_agg(s.body ORDER BY a.ord),'[]') FROM unnest($2::text[]) WITH ORDINALITY a(id,ord) JOIN external_snapshots s ON s.source=$1 AND s.entity_type='release' AND s.entity_id=a.id AND s.request='album_tracks'`, a.source.ID, old.AlbumIDs).Scan(&albums)
				if err != nil {
					return pluginEvidence{}, MatchResult{}, err
				}
				if err = json.Unmarshal(albums, &old.Proof.Albums); err != nil {
					return pluginEvidence{}, MatchResult{}, err
				}
			}
			prior := decidePlugin(e, a.source.ID, old.Proof)
			unchanged := pluginStatus(prior) == old.Status && slices.Equal(prior.Conflicts, old.Conflicts)
			// 规则 3 把本发行自己的已有对应记成冲突；用当时的曲表重判即可。
			retained := old.Status == "conflict" && slices.Contains(old.Conflicts, "existing_link") && retainedPluginAlbum(original, a.source.ID, prior) != ""
			if len(old.Proof.Albums) == len(old.AlbumIDs) && (unchanged || retained) {
				a.fetched = fetched
				a.offline = true
				a.cursor.Route = old.Proof.Route
				return old.Proof, prior, nil
			}
		}
	}
	var proof pluginEvidence
	if ids := pluginFileIDs(e, a.source.FileIDKeys); len(ids) > 0 {
		proof, err = a.collectFileIDs(ctx, e, ids)
		if err != nil {
			return proof, MatchResult{}, err
		}
	}
	if len(proof.Albums) == 0 {
		names, err := a.collect(ctx, e)
		if err != nil {
			return names, MatchResult{}, err
		}
		if names.Route != "" {
			proof = names
		}
	}
	return proof, decidePlugin(e, a.source.ID, proof), nil
}

func pluginLocalDigest(e catalog.CurationEvidence) string {
	var ids []map[string][]string
	for _, track := range e.Tracks {
		if len(track.FileIDs) > 0 {
			ids = append(ids, track.FileIDs)
		}
	}
	return digest([]any{IdentityDigest(e), e.FileDigest, ids})
}

func (a *pluginAttempt) snapshotIdentity(e catalog.CurationEvidence) string {
	// true 与旧版允许名字查询的快照身份一致。
	return digest([]any{pluginLocalDigest(e), pluginFileIDs(e, a.source.FileIDKeys), true})
}

func (w *Worker) processPluginRelease(ctx context.Context, e catalog.CurationEvidence) error {
	p, err := w.identificationSources(ctx)
	if err != nil {
		return err
	}
	states, err := curation.LoadWorkStates(ctx, w.db, "plugin_release", []string{e.ID})
	if err != nil {
		return err
	}
	state := states[e.ID]
	admissions, err := pluginAdmissions(ctx, w.db, []string{e.ID})
	if err != nil {
		return err
	}
	if !admissions[e.ID] || len(p.plugins) == 0 || state.InputDigest != pluginInput(e, p) {
		return errReleaseChanged
	}
	run := pluginRun{}
	if len(state.Result) > 0 {
		if err = json.Unmarshal(state.Result, &run); err != nil {
			return err
		}
	}
	if run.Plugins == nil {
		run.Plugins = map[string]*pluginCursor{}
	}
	run.Retry = nil
	run.RequeryError = ""
	a := pluginAttempt{w: w, run: &run, state: state}
	status := "done"
	matched := false
	var next *time.Time
	ignored, err := curation.IgnoredPluginSources(ctx, w.db, e.ID)
	if err != nil {
		return err
	}
	for _, s := range p.plugins {
		oldID, requested := run.RequerySources[s.ID]
		if run.RequerySources != nil && !requested || ignored[s.ID] && (state.ManualRequestedAt == nil || requested) {
			continue
		}
		run.Current = s.ID
		cur := run.Plugins[s.ID]
		retrying := false
		if cur == nil || cur.RecheckAt != nil && !w.opts.Now().Before(*cur.RecheckAt) || cur.awaitsSource() && !w.policy.HasFailure(s.ID) {
			fresh := &pluginCursor{}
			if cur != nil && cur.Status == "query_error" {
				// 每天的自动重试从头查，失败次数和这一轮的起始时间接着算。查询途中仍记查询出错，
				// 待处理列表不会少掉这一项，这时确认都不匹配也包含这个来源。
				retrying = true
				fresh.Status, fresh.RecheckAt, fresh.Failures, fresh.Retry = cur.Status, cur.RecheckAt, cur.Failures, cur.Retry
			}
			cur = fresh
			run.Plugins[s.ID] = cur
		}
		a.source, a.cursor = s, cur
		if cur.Cache == nil {
			cur.Cache = map[string]json.RawMessage{}
		}
		backoff := cur.Status == "try_later" && cur.Retry != nil && cur.Retry.Kind == "album" && w.opts.Now().Before(cur.Retry.At)
		if cur.Status == "" || retrying || cur.Status == "try_later" && !backoff {
			if !retrying {
				cur.Status = ""
			}
			a.finder, _ = w.sources.AlbumFinder(s.ID)
			proof, m, err := a.identify(ctx, e)
			cur.Status, cur.RecheckAt = "", nil
			var pause *sources.QueuePause
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case errors.Is(err, errPluginLimit):
				m = uncertain(newMatch("album", "search"), "request_limit")
				m.Source = s.ID
			case failureCode(err) == "source_disabled" || failureCode(err) == "not_found":
				return errReleaseChanged
			case err != nil && queueHandles(ctx, err):
				return err
			case errors.As(sourceFailure(ctx, s.ID, err), &pause):
				own := ""
				if cur.Retry != nil {
					own = ownFault(cur.Retry.Kind, cur.Retry.Source)
				}
				fault, stopped := w.itemAtFault(ctx, pause, own)
				if stopped != nil {
					return stopped
				}
				if fault {
					a.fail(ctx, pluginRetry{Kind: "album", Reason: "request_failed"}, true, sourceFaultInterval, err)
				} else {
					a.fail(ctx, pluginRetry{Kind: "source", Reason: pause.Reason, At: pause.RetryAt}, pause.Caused, 0, err)
				}
			case errors.Is(err, sources.ErrInvalidResponse):
				if oldID == "" {
					// 普通识别的坏响应不快速重试，直接等每天的自动重试。
					cur.Failures = max(cur.Failures, queryFailureLimit-1)
				}
				a.fail(ctx, pluginRetry{Kind: "album", Reason: "invalid_response"}, true, sources.SourceRetryDelay(0), err)
			case err != nil:
				a.failInternal(ctx, err)
			case proof.Route == "":
				cur.Status = "skipped"
			}
			if cur.Status == "" {
				if m.Status == "matched" {
					for _, l := range pluginLinks(e.ID, m) {
						if hasMarker(e.Suppressions, l.ObjectType, l.ObjectID, "external_link", s.ID+"\x00"+l.ExternalID) {
							m.Status, m.Rule = "no_usable_candidates", "candidates_revoked"
							m.Conflicts = []string{"suppressed"}
							break
						}
					}
				}
				err = w.savePluginDecision(ctx, e, &a, proof, m)
				if failureCode(err) == "occupied" {
					m = uncertain(m, "existing_link")
					err = w.savePluginDecision(ctx, e, &a, proof, m)
				}
				if errors.Is(err, errPluginSourceChanged) {
					cur.Status = "skipped"
				} else if err != nil && queueHandles(ctx, err) {
					return err
				} else if err != nil {
					a.failInternal(ctx, err)
				} else {
					cur.Status = pluginStatus(m)
				}
				if cur.Status == "unmatched" {
					at := a.fetched.AddDate(0, 0, 90)
					cur.RecheckAt = &at
				}
				if cur.Status == "matched" && !requested {
					return nil
				}
			}
			switch cur.Status {
			case "try_later":
				if requested {
					run.RequeryError = cur.Retry.Reason
					cur.Calls = len(cur.Cache)
				}
			case "query_error":
				if oldID != "" {
					run.RequeryError = cur.Retry.Reason
				}
				cur.Cache = nil
			default:
				cur.Retry, cur.Failures, cur.Cache = nil, 0, nil
			}
			if err = a.save(ctx, "pending", nil); err != nil {
				return err
			}
		}
		recheck := cur.RecheckAt
		if cur.awaitsSource() && !w.policy.HasFailure(s.ID) {
			// 保存前来源刚恢复，不会再有恢复通知。
			now := w.opts.Now()
			recheck = &now
		}
		if recheck != nil && (next == nil || recheck.Before(*next)) {
			next = recheck
		}
		if cur.Status == "try_later" && (run.Retry == nil || cur.Retry.earlier(*run.Retry)) {
			run.Retry = cur.Retry
		}
		if cur.Status == "unmatched" && status == "done" {
			status = "unmatched"
		}
		if cur.Status == "conflict" {
			status = "conflict"
		} else if cur.Status == "query_error" && status != "conflict" {
			status = "query_error"
		}
		if oldID != "" && cur.Status != "skipped" || cur.Status == "matched" {
			matched = true
		}
	}
	run.Current = ""
	if run.Retry != nil {
		if err := a.save(ctx, "try_later", &run.Retry.At); err != nil || run.Retry.Kind != "source" {
			return err
		}
		state.Status, state.NextAttemptAt = "try_later", &run.Retry.At
		_, err := w.alignWait(ctx, state, &sources.QueuePause{Source: run.Retry.Source})
		return err
	}
	if matched {
		status, next = "matched", nil
	}
	return a.save(ctx, status, next)
}
