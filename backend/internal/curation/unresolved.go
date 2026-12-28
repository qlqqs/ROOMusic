package curation

import (
	"cmp"
	"context"
	"encoding/json"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// queryErrorSourcesSQL 列出查询出错的启用来源：MusicBrainz 看 release 工作行，插件看 plugin_release 里自己的游标。
// 整行的状态由全部插件合成，别的插件有冲突或在等重试时会盖过出错的那个，所以按游标判断。
// at 是这一轮第一次失败的时间，每天自动重试不会改变它。
const queryErrorSourcesSQL = `SELECT s.target_id AS release_id,'` + apicontract.MusicBrainz + `' AS source,
 coalesce((s.result#>>'{retry,since}')::timestamptz,s.updated_at) AS at
 FROM curation_work_states s WHERE s.subject='release' AND s.status='query_error' AND ` + requeryMBEnabledSQL + `
 UNION ALL SELECT s.target_id,c.key,coalesce((c.value#>>'{retry,since}')::timestamptz,s.updated_at)
 FROM curation_work_states s CROSS JOIN LATERAL jsonb_each(s.result->'plugins') c
 WHERE s.subject='plugin_release' AND s.status IN ('query_error','conflict','try_later','pending')
 AND c.value->>'status'='query_error' AND c.key IN (` + enabledIdentificationPlugins + `)`

// openQueryErrorsSQL 是还需要处理的查询出错：没有任何来源已匹配，该来源也没有生效的忽略。
// 待处理列表、进度里的数量和“确认都不匹配”共用；可见与可整理由调用方限定。
const openQueryErrorsSQL = `SELECT m.release_id,m.source,m.at FROM (` + queryErrorSourcesSQL + `) m WHERE ` + noMatchedSourceSQL + `
 AND NOT EXISTS (SELECT FROM ` + activeDismissals + ` d WHERE d.release_id=m.release_id AND d.source=m.source)`

// localFingerprint 是本机计算声纹的步骤。它失败时记在 retry.source 里，但不是登记过的来源。
const localFingerprint = "local_fingerprint"

// MatchUnresolved 说明一个来源为什么还没有结论。Source 是真正出错的来源，识别 MusicBrainz 时可能是 AcoustID。
type MatchUnresolved struct {
	State      string     `json:"state"`
	Source     string     `json:"source"`
	SourceName string     `json:"source_name"`
	Reason     *string    `json:"reason"`
	FailedAt   *time.Time `json:"failed_at"`
	RetryAt    *time.Time `json:"retry_at"`
}

type failedLookup struct {
	Source   string     `json:"source"`
	Reason   *string    `json:"reason"`
	FailedAt *time.Time `json:"failed_at"`
	RetryAt  *time.Time `json:"retry_at"`
}

type lookupWork struct {
	Status  string        `json:"status"`
	RetryAt *time.Time    `json:"next_attempt_at"`
	Retry   *failedLookup `json:"retry"`
	Plugins map[string]struct {
		Status    string        `json:"status"`
		RecheckAt *time.Time    `json:"recheck_at"`
		Retry     *failedLookup `json:"retry"`
	} `json:"plugins"`
}

// lookup 返回一个来源自己的状态和失败记录，没有查过时状态为空。
func (w lookupWork) lookup(source string) (string, failedLookup) {
	var last failedLookup
	if source == apicontract.MusicBrainz {
		if w.Retry != nil {
			last = *w.Retry
		}
		last.RetryAt = w.RetryAt
		if w.Status == "done" {
			return apicontract.UnresolvedUnidentified, last
		}
		return w.Status, last
	}
	cursor := w.Plugins[source]
	if cursor.Retry != nil {
		last = *cursor.Retry
	}
	switch cursor.Status {
	case "query_error":
		last.RetryAt = cursor.RecheckAt
		if w.Status == "matched" || w.Status == "done" {
			// 整行已经结束，这个插件不会再自动重试。
			last.RetryAt = nil
		}
	case "try_later":
		if w.Retry != nil && w.Retry.Source == source {
			// 来源提前恢复或又进入新的暂停时，只更新整行的时间。
			last.RetryAt = w.RetryAt
		}
	case "skipped":
		return apicontract.UnresolvedUnidentified, last
	}
	return cursor.Status, last
}

// markUnresolved 给还没有结论的启用来源补上原因。已匹配、有冲突和已忽略的来源以结论为准；
// 旧结论是未匹配时，重新查询出错或在等重试仍要说明。
func (s *Sources) markUnresolved(ctx context.Context, q operations.Queryer, id string, details *MatchDetails) error {
	var release, plugins lookupWork
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT coalesce(jsonb_object_agg(subject,jsonb_build_object('status',status,
 'next_attempt_at',next_attempt_at,'retry',result->'retry','plugins',result->'plugins')),'{}')
 FROM curation_work_states WHERE target_id=$1 AND subject IN ('release','plugin_release')`, id).Scan(&raw)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &struct {
		Release *lookupWork `json:"release"`
		Plugins *lookupWork `json:"plugin_release"`
	}{&release, &plugins}); err != nil {
		return err
	}
	results := make(map[string]ReleaseMatchResult, len(details.Results))
	for _, r := range details.Results {
		results[r.Source] = r
	}
	for i := range details.Sources {
		source := &details.Sources[i]
		result, concluded := results[source.ID]
		if !source.Enabled || concluded && (result.Status != "unmatched" || result.Dismissal != nil) {
			continue
		}
		work := plugins
		if source.ID == apicontract.MusicBrainz {
			work = release
		}
		state, last := work.lookup(source.ID)
		switch state {
		case apicontract.UnresolvedUnidentified:
			if !concluded {
				source.Unresolved = &MatchUnresolved{State: state, Source: source.ID, SourceName: source.Name}
			}
		case apicontract.UnresolvedQueryError, apicontract.UnresolvedTryLater:
			failed := cmp.Or(last.Source, source.ID)
			name := source.Name
			if failed != source.ID {
				name = s.SourceName(ctx, failed)
			}
			source.Unresolved = &MatchUnresolved{State: state, Source: failed, SourceName: name,
				Reason: last.Reason, FailedAt: last.FailedAt, RetryAt: last.RetryAt}
		}
	}
	return nil
}

// SourceName 返回来源的显示名称，供识别状态和后台队列使用。已卸载的插件没有登记，只能给出编号。
func (s *Sources) SourceName(ctx context.Context, id string) string {
	if id == localFingerprint {
		return i18n.T("声纹计算", "Fingerprinting").In(i18n.FromContext(ctx))
	}
	if reg, ok := s.lookup(id); ok {
		return reg.Declaration.Name
	}
	return id
}
