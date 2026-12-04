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
	names   bool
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
 AND redo_requested_at IS NOT DISTINCT FROM $8::timestamptz
 AND (NOT $7 OR `+pluginNameGateSQL+`) AND `+pluginWorkMatchGateSQL, a.state.TargetID, a.state.Generation, a.state.InputDigest, status, jsonValue(result), at, a.names, a.state.RedoRequestedAt)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err == nil && n == 0 {
		return errReleaseChanged
	}
	return err
}

const pluginNameGateSQL = `NOT EXISTS(SELECT FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz' AND status='matched')
 AND NOT EXISTS(SELECT FROM curation_work_states WHERE subject='release' AND target_id=$1 AND status='matched')`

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
	if len(proof.Albums) == 0 && a.names {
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
	return digest([]any{pluginLocalDigest(e), pluginFileIDs(e, a.source.FileIDKeys), a.names})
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
	admissions, err := pluginAdmissions(ctx, w.db, []string{e.ID}, p.mbEnabled)
	if err != nil {
		return err
	}
	admission, ok := admissions[e.ID]
	if !ok || admission.waitingForMB || len(p.plugins) == 0 || !admission.eligible(e, p.plugins) || state.InputDigest != pluginInput(e, p, admission.names) {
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
	a := pluginAttempt{w: w, run: &run, state: state, names: admission.names}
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
		if cur == nil || cur.RecheckAt != nil && !w.opts.Now().Before(*cur.RecheckAt) {
			cur = &pluginCursor{}
			run.Plugins[s.ID] = cur
		}
		a.source, a.cursor = s, cur
		if cur.Cache == nil {
			cur.Cache = map[string]json.RawMessage{}
		}
		if cur.Status == "" || cur.Status == "try_later" {
			cur.Retry = nil
			a.finder, _ = w.sources.AlbumFinder(s.ID)
			proof, m, err := a.identify(ctx, e)
			switch {
			case ctx.Err() != nil:
				return ctx.Err()
			case errors.Is(err, errPluginLimit):
				m = uncertain(newMatch("album", "search"), "request_limit")
				m.Source = s.ID
			case curation.IsSourceUnavailable(err) || errors.Is(err, context.DeadlineExceeded):
				var pause *sources.QueuePause
				if !errors.As(err, &pause) {
					pause = w.policy.Unavailable(s.ID)
				}
				cur.Status = "try_later"
				cur.Retry = &pluginRetry{Source: s.ID, Step: cur.Route, Kind: "source", Reason: pause.Reason, At: pause.RetryAt}
			case errors.Is(err, sources.ErrInvalidResponse):
				cur.Status = "query_error"
				if oldID != "" {
					cur.Failures++
					run.RequeryError = "invalid_response"
					if cur.Failures < 3 {
						cur.Status = "try_later"
						cur.Retry = &pluginRetry{Source: s.ID, Step: cur.Route, Kind: "album", Reason: "invalid_response", At: w.opts.Now().Add(sources.SourceRetryDelay(cur.Failures - 1))}
					}
				}
			case failureCode(err) == "source_disabled" || failureCode(err) == "not_found":
				return errReleaseChanged
			case err != nil:
				return err
			case proof.Route == "":
				cur.Status = "skipped"
			}
			if cur.Retry != nil && requested {
				run.RequeryError = cur.Retry.Reason
				cur.Calls = len(cur.Cache)
			}
			if cur.Retry == nil && cur.Status != "query_error" && cur.Status != "skipped" {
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
				} else if err != nil {
					return err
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
			if cur.Retry == nil {
				cur.Cache = nil
			}
			if err = a.save(ctx, "pending", nil); err != nil {
				return err
			}
		}
		if cur.RecheckAt != nil && (next == nil || cur.RecheckAt.Before(*next)) {
			next = cur.RecheckAt
		}
		if cur.Retry != nil && (run.Retry == nil || cur.Retry.At.Before(run.Retry.At)) {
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
		return a.save(ctx, "try_later", &run.Retry.At)
	}
	if matched {
		status, next = "matched", nil
	}
	return a.save(ctx, status, next)
}
