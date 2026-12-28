package app

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLQueryErrorInboxLifecycle(t *testing.T) {
	f := newLookupFixture(t)
	const title = "查询出错的专辑"
	failed := f.album(t, title, apicontract.MusicBrainz, answerBroken)
	f.settle(t, "release", map[string]string{failed: "query_error"})
	if n := f.lookups(apicontract.MusicBrainz, title); n != 3 {
		t.Fatalf("坏响应应请求三次后停下，实际 %d 次", n)
	}
	// 之后才没认出的专辑排在前面。
	f.clock.advance(t, time.Hour)
	later := f.album(t, "没认出的专辑")
	f.settle(t, "release", map[string]string{later: "unmatched"})

	read := func() (inboxTestItem, time.Time) {
		t.Helper()
		page, _ := readInbox(t, f.integrationTestApplication, &f.admin, "?category=source")
		requireInboxKeys(t, page, "release:"+later, "release:"+failed)
		item := page.Items[1]
		if item.Open.Source.State != "query_error" || page.Items[0].Open.Source.State != "unmatched" {
			t.Fatalf("待处理的来源状态：%+v、%+v", page.Items[0].Open.Source, item.Open.Source)
		}
		unresolved := matchSource(t, f.details(t, failed), apicontract.MusicBrainz).Unresolved
		if unresolved == nil || unresolved.RetryAt == nil {
			t.Fatalf("来源对照缺少下次重试的时间：%+v", unresolved)
		}
		return item, *unresolved.RetryAt
	}
	if states, progress := f.sourceQueue(t), f.progress(t); !reflect.DeepEqual(states, map[string]string{failed: "query_error", later: "unmatched"}) || progress.QueryError != 1 {
		t.Fatalf("待处理 %v，曲库页的查询出错 %d", states, progress.QueryError)
	}
	before, retryAt := read()

	f.clock.advance(t, retryAt.Sub(f.clock.options().Now()))
	if n := f.lookups(apicontract.MusicBrainz, title); n != 4 {
		t.Fatalf("到期后应自动重试一次，累计请求 %d 次", n)
	}
	after, next := read()
	if !after.At.Equal(before.At) {
		t.Errorf("自动重试把这一项从 %v 移到了 %v", before.At, after.At)
	}
	if !next.Equal(retryAt.Add(24 * time.Hour)) {
		t.Errorf("下次重试 %v，期望 %v", next, retryAt.Add(24*time.Hour))
	}

	f.set(apicontract.MusicBrainz, title, answerMatch)
	f.clock.advance(t, 24*time.Hour)
	if states := f.sourceQueue(t); !reflect.DeepEqual(states, map[string]string{later: "unmatched"}) || conclusion(f.details(t, failed), apicontract.MusicBrainz) != "matched" {
		t.Errorf("重试认出后应离开列表：%v", states)
	}
	if n := f.progress(t).QueryError; n != 0 {
		t.Errorf("重试认出后曲库页仍有 %d 张查询出错", n)
	}
}

func TestPostgreSQLQueryErrorInboxMembership(t *testing.T) {
	const mb = apicontract.MusicBrainz
	t.Run("不需要处理的不进列表", func(t *testing.T) {
		t.Parallel()
		f := newLookupFixture(t)
		matched := f.album(t, "已匹配后重查失败", mb, answerMatch)
		ignored := f.album(t, "已忽略", mb, answerBroken)
		missing := f.album(t, "文件不在", mb, answerBroken)
		podcast := f.album(t, "归为播客", mb, answerBroken)
		f.settle(t, "release", map[string]string{matched: "matched", ignored: "query_error", missing: "query_error", podcast: "query_error"})
		if got, want := f.sourceQueue(t), map[string]string{ignored: "query_error", missing: "query_error", podcast: "query_error"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("待处理 %v，期望 %v", got, want)
		}

		f.dismiss(t, ignored)
		mustExec(t, f.integrationTestApplication, `UPDATE tracks SET source_status='missing' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, missing)
		mustExec(t, f.integrationTestApplication, `UPDATE tracks SET scan_tags='{"podcast":true}' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, podcast)
		f.set(mb, "已匹配后重查失败", answerBroken)
		f.forget(t)
		requireStewardAPIStatus(t, f.request(t, http.MethodPost, curationBase+"/requery", map[string]string{"scope": "all"}, &f.admin, idempotencyHeader(uuid.New())), http.StatusOK)
		d := f.clock.advance(t, 7*time.Hour)
		f.follow(t, d, "release", map[string]string{matched: "matched"})
		waiting, unnamed := f.album(t, "等待重试", mb, answerFailing), f.unnamed(t, "缺少艺人")
		f.settle(t, "release", map[string]string{waiting: "try_later", unnamed: "done"})
		if n := countRows(t, f.integrationTestApplication, `SELECT count(*) FROM curation_work_states WHERE target_id=$1 AND subject='release' AND status='matched' AND result ? 'requery_error'`, matched); n != 1 {
			t.Fatalf("已匹配的专辑重查应失败并保留原来的对应：%s", b3WorkState(t, f.integrationTestApplication, "release", matched).Result)
		}
		if got := f.sourceQueue(t); len(got) != 0 {
			t.Errorf("这些专辑都不需要处理，列表却有 %v", got)
		}
		if n := f.progress(t).QueryError; n != 0 {
			t.Errorf("曲库页仍计入 %d 张查询出错", n)
		}
	})
	t.Run("几种状态并存只有一项", func(t *testing.T) {
		t.Parallel()
		f := newLookupFixture(t, identFirst, identSecond)
		conflict := f.album(t, "冲突、出错、没认出", mb, answerConflict, identFirst, answerBroken)
		failed := f.album(t, "出错、没认出", identFirst, answerBroken)
		failedMB := f.album(t, "只有 MusicBrainz 出错", mb, answerBroken)
		unmatched := f.album(t, "都没认出")
		f.settle(t, "plugin_release", map[string]string{conflict: "query_error", failed: "query_error", failedMB: "unmatched", unmatched: "unmatched"})
		f.follow(t, time.Second, "release", map[string]string{failedMB: "query_error"})
		want := map[string]string{conflict: "conflict", failed: "query_error", failedMB: "query_error", unmatched: "unmatched"}
		if got := f.sourceQueue(t); !reflect.DeepEqual(got, want) {
			t.Fatalf("待处理 %v，期望 %v", got, want)
		}
		if n := f.progress(t).QueryError; n != 3 {
			t.Errorf("曲库页计入 %d 张查询出错，期望 3", n)
		}
		for id := range want {
			f.dismiss(t, id)
			delete(want, id)
			if got := f.sourceQueue(t); !reflect.DeepEqual(got, want) {
				t.Fatalf("确认一张都不匹配后待处理 %v，期望 %v", got, want)
			}
		}
	})
}

// expectedLookup 是来源对照里一个来源应有的样子。conclusion 与 state 为空表示没有。
type expectedLookup struct {
	conclusion, state, reason string
	dismissed                 bool
}

func (f *lookupFixture) checkLookup(t *testing.T, id, source string, want expectedLookup) {
	t.Helper()
	details := f.details(t, id)
	got := matchSource(t, details, source)
	if status := conclusion(details, source); status != want.conclusion {
		t.Errorf("%s 的结论是 %q，期望 %q", source, status, want.conclusion)
	}
	for _, r := range details.Results {
		if r.Source == source && (r.Dismissal != nil) != want.dismissed {
			t.Errorf("%s 的忽略记录 %+v", source, r.Dismissal)
		}
	}
	u := got.Unresolved
	if want.state == "" {
		if u != nil {
			t.Errorf("%s 不应再说明没有结论的原因：%+v", source, u)
		}
		return
	}
	if u == nil {
		t.Fatalf("%s 缺少没有结论的原因，期望 %s", source, want.state)
	}
	if u.State != want.state || u.Source != source || u.SourceName != got.Name || got.Name == "" {
		t.Errorf("%s 没有结论的原因 %+v", source, u)
	}
	if want.reason == "" {
		if u.Reason != nil || u.FailedAt != nil || u.RetryAt != nil {
			t.Errorf("%s 没有失败过，不应有原因和时间：%+v", source, u)
		}
		return
	}
	if u.Reason == nil || *u.Reason != want.reason || u.FailedAt == nil || u.RetryAt == nil {
		t.Fatalf("%s 的失败原因 %+v，期望 %s", source, u, want.reason)
	}
	now := f.clock.options().Now()
	if u.FailedAt.After(now) || u.FailedAt.Before(now.Add(-24*time.Hour)) {
		t.Errorf("%s 的失败时间 %v 不在程序时间 %v 之前的一天内", source, u.FailedAt, now)
	}
	wait := u.RetryAt.Sub(*u.FailedAt).Round(time.Second)
	switch {
	case want.state == apicontract.UnresolvedQueryError && wait != 24*time.Hour,
		want.reason == "request_failed" && want.state == apicontract.UnresolvedTryLater && wait != 10*time.Minute && wait != 20*time.Minute,
		want.reason == "rate_limited" && wait < 10*time.Minute:
		t.Errorf("%s 失败后 %v 才重试，状态 %s、原因 %s", source, wait, want.state, want.reason)
	}
}

func TestPostgreSQLMatchResultsUnresolved(t *testing.T) {
	for _, source := range []string{apicontract.MusicBrainz, identFirst} {
		t.Run(source, func(t *testing.T) {
			t.Parallel()
			f := newLookupFixture(t)
			subject := "release"
			if source != apicontract.MusicBrainz {
				f.enable(t, apicontract.MusicBrainz, false)
				f.addPlugin(t, source, "1.0.0")
				subject = "plugin_release"
				f.mock.groups = []string{"group-a", "group-b"}
			}
			unchecked := f.album(t, "还没查")
			f.checkLookup(t, unchecked, source, expectedLookup{})

			// 插件的假目录只认得 identTitle，先让它分不出，再改成只剩一个。
			title := map[bool]string{true: "对得上或分不出", false: identTitle}[subject == "release"]
			conflict := f.album(t, title, source, answerConflict)
			unmatched := f.album(t, "没认出")
			broken := f.album(t, "内容无效", source, answerBroken)
			failing := f.album(t, "只有这张失败", source, answerFailing)
			f.settle(t, subject, map[string]string{unchecked: "unmatched", conflict: "conflict", unmatched: "unmatched", broken: "query_error", failing: "try_later"})
			f.checkLookup(t, unmatched, source, expectedLookup{conclusion: "unmatched"})
			f.checkLookup(t, conflict, source, expectedLookup{conclusion: "conflict"})
			f.checkLookup(t, broken, source, expectedLookup{state: "query_error", reason: "invalid_response"})
			f.checkLookup(t, failing, source, expectedLookup{state: "try_later", reason: "request_failed"})
			f.follow(t, time.Second, subject, map[string]string{failing: "query_error"})
			f.checkLookup(t, failing, source, expectedLookup{state: "query_error", reason: "request_failed"})

			// 没认出之后重查又出错，结论还在，同时说明这次为什么没有新结论。
			f.set(source, "没认出", answerBroken)
			f.forget(t)
			f.backdate(t)
			requireStewardAPIStatus(t, f.post(t, unmatched, "recheck", nil), http.StatusAccepted)
			f.settle(t, subject, map[string]string{unmatched: "query_error"})
			f.checkLookup(t, unmatched, source, expectedLookup{conclusion: "unmatched", state: "query_error", reason: "invalid_response"})

			f.dismiss(t, unmatched)
			f.checkLookup(t, unmatched, source, expectedLookup{conclusion: "unmatched", dismissed: true})

			unnamed := f.unnamed(t, "缺少艺人")
			if subject == "plugin_release" {
				mustExec(t, f.integrationTestApplication, `UPDATE tracks SET title='' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, unnamed)
				refreshFixtureLayers(t, f.integrationTestApplication, unnamed)
			}
			f.set(source, title, answerMatch)
			f.mock.mu.Lock()
			f.mock.groups = []string{"group-a"}
			f.mock.mu.Unlock()
			f.forget(t)
			f.backdate(t)
			requireStewardAPIStatus(t, f.post(t, conflict, "recheck", nil), http.StatusAccepted)
			f.settle(t, subject, map[string]string{conflict: "matched"})
			f.checkLookup(t, conflict, source, expectedLookup{conclusion: "matched"})
			f.checkLookup(t, unnamed, source, expectedLookup{state: "unidentified"})

			limited := f.album(t, "限流", source, answerLimited)
			f.settle(t, subject, map[string]string{limited: "try_later"})
			f.checkLookup(t, limited, source, expectedLookup{state: "try_later", reason: "rate_limited"})

			f.enable(t, source, false)
			f.checkLookup(t, broken, source, expectedLookup{})
			if got := matchSource(t, f.details(t, broken), source); got.Enabled {
				t.Errorf("停用的来源仍标为启用：%+v", got)
			}
		})
	}
}

func TestPostgreSQLQueryErrorRequery(t *testing.T) {
	const mb = apicontract.MusicBrainz
	f := newLookupFixture(t, identFirst)
	failedMB := f.album(t, "MusicBrainz 出错", mb, answerBroken)
	failedPlugin := f.album(t, "插件出错", identFirst, answerBroken)
	matched := f.album(t, "已匹配", mb, answerMatch)
	f.settle(t, "release", map[string]string{failedMB: "query_error", failedPlugin: "unmatched", matched: "matched"})
	f.follow(t, time.Second, "plugin_release", map[string]string{failedPlugin: "query_error"})

	for source, id := range map[string]string{mb: failedMB, identFirst: failedPlugin} {
		title := map[string]string{mb: "MusicBrainz 出错", identFirst: "插件出错"}[source]
		if !f.details(t, id).Recheckable {
			t.Errorf("%s 出错的专辑应能重新查询", source)
		}
		before := f.lookups(source, title)
		requireStewardAPIStatus(t, f.post(t, id, "recheck", nil), http.StatusAccepted)
		f.clock.advance(t, time.Second)
		if n := f.lookups(source, title); n != before+1 {
			t.Errorf("重新查询单张后 %s 多请求 %d 次，期望 1", source, n-before)
		}
	}
	f.settle(t, "release", map[string]string{failedMB: "query_error", failedPlugin: "unmatched"})
	f.follow(t, time.Second, "plugin_release", map[string]string{failedPlugin: "query_error"})

	writer := curation.NewWriter(f.database, f.dataDirectory, nil)
	counts, err := writer.RequeryCounts(t.Context())
	requireCurationOK(t, err)
	if counts.Unsettled < 2 || counts.All != 3 || counts.Excluded != 0 {
		t.Fatalf("重新查询的预览数目 %+v", counts)
	}
	queue := func(scope string, want int) {
		t.Helper()
		stamp := time.Now().UTC().Truncate(time.Microsecond)
		requireCurationOK(t, func() error {
			tx, err := f.database.BeginTx(t.Context(), nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if _, err := curation.QueueRequery(t.Context(), tx, scope, stamp); err != nil {
				return err
			}
			var queued int
			if err := tx.QueryRowContext(t.Context(), `SELECT count(DISTINCT target_id) FROM curation_work_states WHERE redo_requested_at=$1`, stamp).Scan(&queued); err != nil {
				return err
			}
			if queued != want {
				t.Errorf("范围 %s 实际排队 %d 张，预览是 %d 张", scope, queued, want)
			}
			return nil
		}())
	}
	queue(apicontract.RequeryUnsettled, counts.Unsettled)
	queue(apicontract.RequeryAll, counts.All)

	recheckable := f.progress(t).Recheckable
	var receipt struct{ Count int64 }
	response := f.request(t, http.MethodPost, curationBase+"/recheck", nil, &f.admin, idempotencyHeader(uuid.New()))
	requireStewardAPIStatus(t, response, http.StatusOK)
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &receipt))
	if receipt.Count != recheckable || receipt.Count != 2 {
		t.Errorf("批量重新查询排队 %d 张，曲库页显示 %d 张，期望 2", receipt.Count, recheckable)
	}
	before := f.lookups(mb, "MusicBrainz 出错")
	f.clock.advance(t, time.Second)
	if n := f.lookups(mb, "MusicBrainz 出错"); n != before+1 {
		t.Errorf("批量重新查询后多请求 %d 次，期望 1", n-before)
	}
}

// 可重查数、重做预览和“重新查询”实际登记的专辑相同，并且只重问没定下来的插件。
func TestPostgreSQLRecheckableMatchesQueued(t *testing.T) {
	const mb = apicontract.MusicBrainz
	const barcode = "0735000000017"
	type album struct {
		name, title string
		id          string
		on, off     bool // MusicBrainz 开着、停用时算不算没定下来
		plugins     bool // 要不要重问插件
	}
	for _, mbEnabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "MusicBrainz 开着", false: "MusicBrainz 停用"}[mbEnabled], func(t *testing.T) {
			t.Parallel()
			f := newLookupFixture(t, identFirst, identSecond)
			app := f.integrationTestApplication
			catalog := func(offset int, groups ...string) {
				f.mock.mu.Lock()
				defer f.mock.mu.Unlock()
				f.mock.groups, f.mock.albumOffset = groups, offset
			}
			var albums []*album
			add := func(a album, id string) *album {
				a.id = id
				albums = append(albums, &a)
				return &a
			}
			// 插件的假目录只认得 identTitle。先让第一个插件分不出，第二个没有。
			ambiguous := func() {
				catalog(0, "group-a", "group-b")
				f.set(identFirst, identTitle, "")
				f.set(identSecond, identTitle, answerNone)
			}
			ambiguous()
			add(album{name: "都没认出", title: "都没认出", on: true, off: true, plugins: true}, f.album(t, "都没认出"))
			add(album{name: "只有插件查询出错", title: "只有插件查询出错", on: true, off: true, plugins: true}, f.album(t, "只有插件查询出错", identFirst, answerBroken))
			conflict := add(album{name: "插件有冲突", title: identTitle, on: true, off: true, plugins: true}, f.album(t, identTitle))
			// 只有条码，插件没有可用的线索，所以没有结论。
			failedMB := add(album{name: "MusicBrainz 查询出错", title: "只有条码", on: true}, f.unnamed(t, "只有条码"))
			f.set(mb, barcode, answerBroken)
			mustExec(t, app, `UPDATE releases SET barcode=$2 WHERE id=$1`, failedMB.id, barcode)
			mustExec(t, app, `UPDATE tracks SET title='' WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, failedMB.id)
			refreshFixtureLayers(t, app, failedMB.id)
			// 已由插件认出的专辑，MusicBrainz 自己的未匹配仍可以重查。
			picked := add(album{name: "人工给插件选定", title: identTitle, on: true}, f.album(t, identTitle))
			ignored := add(album{name: "整张确认都不匹配", title: "整张确认都不匹配", on: true}, f.album(t, "整张确认都不匹配"))
			known := add(album{name: "MusicBrainz 已匹配，插件未匹配", title: "MusicBrainz 已匹配"}, f.album(t, "MusicBrainz 已匹配", mb, answerMatch))
			group := add(album{name: "只匹配到发行组", title: "只匹配到发行组", on: true}, f.album(t, "只匹配到发行组", mb, answerGroup))
			f.settle(t, "release", map[string]string{albums[0].id: "unmatched", albums[1].id: "unmatched", conflict.id: "unmatched", failedMB.id: "query_error",
				picked.id: "unmatched", ignored.id: "unmatched", known.id: "matched", group.id: "matched"})
			f.follow(t, time.Second, "plugin_release", map[string]string{albums[0].id: "unmatched", albums[1].id: "query_error", conflict.id: "conflict",
				failedMB.id: "done", picked.id: "conflict", ignored.id: "unmatched", known.id: "unmatched"})
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_edition_matches WHERE release_id=$1 AND level='release_group'`, group.id)
			b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1`, failedMB.id)

			requireStewardAPIStatus(t, f.post(t, picked.id, "external-match",
				map[string]string{"entity": "release", "source": identFirst, "external_id": "album-1"}), http.StatusOK)
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND source=$2 AND status='matched'`, picked.id, identFirst)
			f.dismiss(t, ignored.id)

			// 换成只有第二个插件认得，编号与前面的不重复。
			second := func(offset int) {
				catalog(offset, "group-c")
				f.set(identFirst, identTitle, answerNone)
				f.set(identSecond, identTitle, "")
				f.forget(t)
			}
			second(10)
			one := add(album{name: "一个插件已匹配，MusicBrainz 未匹配", title: identTitle, on: true}, f.album(t, identTitle))
			f.settle(t, "plugin_release", map[string]string{one.id: "matched"})
			f.follow(t, time.Second, "release", map[string]string{one.id: "unmatched"})
			second(20)
			f.set(mb, identTitle, answerMatch)
			all := add(album{name: "都已匹配", title: identTitle}, f.album(t, identTitle))
			f.settle(t, "plugin_release", map[string]string{all.id: "matched"})
			f.follow(t, time.Second, "release", map[string]string{all.id: "matched", one.id: "unmatched"})
			f.set(mb, identTitle, answerNone)
			// 停用以后放进来的专辑，MusicBrainz 没有结论。
			f.enable(t, mb, false)
			second(30)
			unseen := add(album{name: "一个插件已匹配，MusicBrainz 没查过", title: identTitle}, f.album(t, identTitle))
			ignoredOnly := add(album{name: "插件的结论已忽略，MusicBrainz 没查过", title: "只忽略插件"}, f.album(t, "只忽略插件"))
			f.settle(t, "plugin_release", map[string]string{unseen.id: "matched", ignoredOnly.id: "unmatched"})
			f.dismiss(t, ignoredOnly.id)
			for _, id := range []string{one.id, unseen.id} {
				b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND source=$2 AND status='unmatched'`, id, identFirst)
			}
			b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_release_match_results WHERE release_id IN ($1,$2) AND source='musicbrainz'`, unseen.id, ignoredOnly.id)

			ambiguous()
			f.forget(t)
			f.backdate(t)
			if mbEnabled {
				f.enable(t, mb, true)
			}
			want, wantPlugins := map[string]bool{}, map[string]bool{}
			for _, a := range albums {
				if mbEnabled && a.on || !mbEnabled && a.off {
					want[a.name] = true
				}
				if a.plugins {
					wantPlugins[a.name] = true
				}
			}
			counts, err := curation.NewWriter(f.database, f.dataDirectory, nil).RequeryCounts(t.Context())
			requireCurationOK(t, err)
			recheckable := f.progress(t).Recheckable
			mark := programString(t, app, `SELECT clock_timestamp()::text`)
			var receipt struct{ Count int }
			response := f.request(t, http.MethodPost, curationBase+"/recheck", nil, &f.admin, idempotencyHeader(uuid.New()))
			requireStewardAPIStatus(t, response, http.StatusOK)
			requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &receipt))
			if int(recheckable) != len(want) || counts.Unsettled != len(want) || receipt.Count != len(want) {
				t.Errorf("曲库页显示 %d 张，重做预览 %d 张，实际登记 %d 张，期望 %d", recheckable, counts.Unsettled, receipt.Count, len(want))
			}
			queued := func(subject string) map[string]bool {
				t.Helper()
				names := map[string]bool{}
				for _, a := range albums {
					if countRows(t, app, `SELECT count(*) FROM curation_work_states WHERE subject=$1 AND target_id=$2 AND needs_work AND manual_requested_at>=$3::timestamptz`, subject, a.id, mark) == 1 {
						names[a.name] = true
					}
				}
				return names
			}
			if got := queued("release"); !reflect.DeepEqual(got, want) {
				t.Errorf("登记的专辑 %v，期望 %v", got, want)
			}
			if got := queued("plugin_release"); !reflect.DeepEqual(got, wantPlugins) {
				t.Errorf("重问插件的专辑 %v，期望 %v", got, wantPlugins)
			}

			requests := func() map[[2]string]int {
				f.lookupAnswers.mu.Lock()
				defer f.lookupAnswers.mu.Unlock()
				return maps.Clone(f.requests)
			}
			before := requests()
			f.clock.advance(t, time.Second)
			after := requests()
			more := map[[2]string]int{}
			for _, a := range albums {
				for _, source := range []string{identFirst, identSecond} {
					key := [2]string{source, a.title}
					if n := after[key] - before[key]; n > 0 {
						more[key] = n
					}
				}
			}
			wantMore := map[[2]string]int{}
			for _, a := range albums {
				if a.plugins {
					wantMore[[2]string{identFirst, a.title}], wantMore[[2]string{identSecond, a.title}] = 1, 1
				}
			}
			if !reflect.DeepEqual(more, wantMore) {
				t.Errorf("登记之后插件多出的请求 %v，期望 %v", more, wantMore)
			}
			if !mbEnabled {
				for key, n := range after {
					if key[0] == mb && n != before[key] {
						t.Errorf("停用后仍向 MusicBrainz 查了 %s", key[1])
					}
				}
			}
		})
	}
}

// 停用 MusicBrainz 后，只有它的旧结论的专辑没有可以重查的来源。
func TestPostgreSQLRecheckWithoutMusicBrainz(t *testing.T) {
	const mb = apicontract.MusicBrainz
	f := newLookupFixture(t)
	old := f.album(t, "只有旧的未匹配")
	f.settle(t, "release", map[string]string{old: "unmatched"})
	if !f.details(t, old).Recheckable {
		t.Fatal("停用之前应能重新查询")
	}
	f.enable(t, mb, false)
	if details := f.details(t, old); details.Recheckable {
		t.Errorf("停用之后不应能重新查询：%+v", details)
	}
	b3RequireCount(t, f.integrationTestApplication, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz' AND status='unmatched'`, old)
	requireAPIError(t, f.post(t, old, "recheck", nil), http.StatusConflict, "not_unlisted")

	f.addPlugin(t, identFirst, "1.0.0")
	failed := f.album(t, "插件出错", identFirst, answerBroken)
	f.settle(t, "plugin_release", map[string]string{failed: "query_error"})
	if !f.details(t, failed).Recheckable {
		t.Error("插件出错的专辑应能重新查询")
	}
	before := f.lookups(identFirst, "插件出错")
	requireStewardAPIStatus(t, f.post(t, failed, "recheck", nil), http.StatusAccepted)
	f.clock.advance(t, time.Second)
	if n := f.lookups(identFirst, "插件出错"); n != before+1 {
		t.Errorf("重新查询后插件多请求 %d 次，期望 1", n-before)
	}
}

// 别的插件已认出，整行结束：还在等重试的按没查过处理，查询出错的只说原因，不再给下次时间。
func TestPostgreSQLMatchResultsUnresolvedAfterRowFinished(t *testing.T) {
	for _, c := range []struct{ name, answer, cursor, reason string }{
		{"第一个还在等重试", answerLimited, "try_later", ""},
		{"第一个查询出错", answerBroken, "query_error", "invalid_response"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newLookupFixture(t, identFirst, identSecond)
			id := f.album(t, identTitle, identFirst, c.answer)
			f.settle(t, "plugin_release", map[string]string{id: "matched"})
			// 整行为 done 时程序会清空游标，只能直接改状态。
			for _, status := range []string{"matched", "done"} {
				mustExec(t, f.integrationTestApplication, `UPDATE curation_work_states SET status=$2 WHERE subject='plugin_release' AND target_id=$1`, id, status)
				b3RequireCount(t, f.integrationTestApplication, 1, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release' AND target_id=$1
					AND result->'plugins'->$2->>'status'=$3`, id, identFirst, c.cursor)
				details := f.details(t, id)
				if conclusion(details, identSecond) != "matched" {
					t.Fatalf("第二个插件应已认出：%+v", details)
				}
				u := matchSource(t, details, identFirst).Unresolved
				if c.reason == "" {
					if u != nil {
						t.Errorf("整行 %s 时不会再重试，却说明 %+v", status, u)
					}
				} else if u == nil || u.State != c.cursor || u.Reason == nil || *u.Reason != c.reason || u.FailedAt == nil || u.RetryAt != nil {
					t.Errorf("整行 %s 时应只说明原因 %s，实际 %+v", status, c.reason, u)
				}
			}
		})
	}
}

// 内部错误说不出是哪个来源时，后台队列仍写明在等重试和下次时间。
func TestPostgreSQLBackgroundQueueWithoutSource(t *testing.T) {
	f := newLookupFixture(t)
	id := f.album(t, "写入冲突的专辑")
	f.settle(t, "release", map[string]string{id: "unmatched"})
	retryAt := f.clock.options().Now().Add(time.Hour).Truncate(time.Microsecond)
	mustExec(t, f.integrationTestApplication, `UPDATE curation_work_states SET status='try_later',needs_work=false,next_attempt_at=$2,
		result='{"retry":{"kind":"album","source":"","reason":"internal_error"}}' WHERE subject='release' AND target_id=$1`, id, retryAt)
	var progress struct{ Queues []curation.QueueProgress }
	getJSON(t, f.integrationTestApplication, &f.admin, curationBase+"/progress", &progress)
	i := slices.IndexFunc(progress.Queues, func(q curation.QueueProgress) bool { return q.ID == "release" })
	if q := progress.Queues[i]; q.State != "paused" || q.PauseReason == nil || *q.PauseReason != "internal_error" || q.Source != nil || q.RetryAt == nil || !q.RetryAt.Equal(retryAt) {
		t.Errorf("进度里的识别队列 %+v", q)
	}
	var body struct{ Items []backgroundQueue }
	getJSON(t, f.integrationTestApplication, &f.admin, "/api/v1/admin/background/queues", &body)
	i = slices.IndexFunc(body.Items, func(q backgroundQueue) bool { return q.ID == "release" })
	requireBackgroundState(t, body.Items[i], "waiting", "waiting_for_retry")
	if row := body.Items[i]; row.SourceName != nil || row.RetryAt == nil || !row.RetryAt.Equal(retryAt) {
		t.Errorf("后台队列的识别一行 %+v", row)
	}
}

func TestPostgreSQLQueryErrorDismissal(t *testing.T) {
	const mb = apicontract.MusicBrainz
	f := newLookupFixture(t, identFirst)
	cases := []struct {
		title          string
		mb, plugin     string
		before, filled map[string]string
	}{
		{"只有 MusicBrainz 出错", answerBroken, "", map[string]string{identFirst: "unmatched"}, map[string]string{mb: "unmatched"}},
		{"只有插件出错", "", answerBroken, map[string]string{mb: "unmatched"}, map[string]string{identFirst: "unmatched"}},
		{"两个都出错", answerBroken, answerBroken, map[string]string{}, map[string]string{mb: "unmatched", identFirst: "unmatched"}},
		{"一个有冲突一个出错", answerConflict, answerBroken, map[string]string{mb: "conflict"}, map[string]string{identFirst: "unmatched"}},
	}
	ids, releases, plugins, open := make([]string, len(cases)), map[string]string{}, map[string]string{}, map[string]string{}
	status := map[string]string{"": "unmatched", answerBroken: "query_error", answerConflict: "conflict"}
	for i, c := range cases {
		ids[i] = f.album(t, c.title, mb, c.mb, identFirst, c.plugin)
		releases[ids[i]], plugins[ids[i]], open[ids[i]] = status[c.mb], status[c.plugin], "query_error"
	}
	open[ids[3]] = "conflict"
	matched := f.album(t, "已匹配", mb, answerMatch)
	releases[matched] = "matched"
	f.settle(t, "release", releases)
	f.follow(t, time.Second, "plugin_release", plugins)

	conclusions := func(id string) (map[string]string, map[string]bool) {
		t.Helper()
		status, dismissed := map[string]string{}, map[string]bool{}
		for _, r := range f.details(t, id).Results {
			status[r.Source], dismissed[r.Source] = r.Status, r.Dismissal != nil
		}
		return status, dismissed
	}
	refused := func(id string) {
		t.Helper()
		if f.details(t, id).Dismissible {
			t.Errorf("%s 没有可以确认的来源，却标为可以确认", id)
		}
		requireAPIError(t, f.post(t, id, "match-dismissal", map[string]string{"scope": "release", "reason": "没有可以确认的来源"}), http.StatusConflict, "item_stale")
	}
	refused(matched)
	operations := make([]string, len(cases))
	for i, c := range cases {
		if got, _ := conclusions(ids[i]); !reflect.DeepEqual(got, c.before) || !f.details(t, ids[i]).Dismissible {
			t.Fatalf("%s：确认前的结论 %v，期望 %v", c.title, got, c.before)
		}
		operations[i] = f.dismiss(t, ids[i])
		got, dismissed := conclusions(ids[i])
		if len(got) != 2 || !dismissed[mb] || !dismissed[identFirst] {
			t.Errorf("%s：确认后每个来源都应有结论并已忽略，实际 %v、%v", c.title, got, dismissed)
		}
		for source, status := range c.filled {
			if got[source] != status || matchSource(t, f.details(t, ids[i]), source).Unresolved != nil {
				t.Errorf("%s：%s 应补成未匹配且不再说明出错", c.title, source)
			}
		}
		refused(ids[i])
	}
	if got := f.sourceQueue(t); len(got) != 0 {
		t.Fatalf("都确认后不应还有待处理：%v", got)
	}

	requests := func() (n int) {
		for _, c := range cases {
			n += f.lookups(mb, c.title) + f.lookups(identFirst, c.title)
		}
		return n
	}
	before := requests()
	f.forget(t)
	f.clock.advance(t, 25*time.Hour)
	f.clock.advance(t, 25*time.Hour)
	if n := requests(); n != before {
		t.Errorf("确认都不匹配之后仍自动请求了 %d 次", n-before)
	}

	for i, c := range cases {
		f.undo(t, operations[i])
		if got, dismissed := conclusions(ids[i]); !reflect.DeepEqual(got, c.before) || dismissed[mb] || dismissed[identFirst] {
			t.Errorf("%s：撤销后的结论 %v（忽略 %v），期望 %v", c.title, got, dismissed, c.before)
		}
	}
	failing := map[[2]string]int{}
	for _, c := range cases {
		for source, answer := range map[string]string{mb: c.mb, identFirst: c.plugin} {
			if answer == answerBroken {
				failing[[2]string{source, c.title}] = f.lookups(source, c.title)
			}
		}
	}
	d := f.clock.advance(t, time.Second)
	for key, n := range failing {
		if got := f.lookups(key[0], key[1]); got <= n {
			t.Errorf("撤销后应立即重查 %v，请求数仍是 %d", key, got)
		}
	}
	f.follow(t, d, "release", map[string]string{ids[0]: "query_error", ids[2]: "query_error"})
	f.follow(t, time.Second, "plugin_release", map[string]string{ids[1]: "query_error", ids[2]: "query_error", ids[3]: "query_error"})
	if got := f.sourceQueue(t); !reflect.DeepEqual(got, open) {
		t.Errorf("撤销并重查后待处理 %v，期望 %v", got, open)
	}
}

func TestPostgreSQLDismissalDuringLookup(t *testing.T) {
	for _, c := range []struct{ name, source, answer string }{
		{"MusicBrainz 回来仍出错", apicontract.MusicBrainz, answerBroken},
		{"MusicBrainz 回来有结果", apicontract.MusicBrainz, answerMatch},
		{"插件回来仍出错", identFirst, answerBroken},
		{"插件回来有结果", identFirst, answerMatch},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newLookupFixture(t)
			subject := "release"
			if c.source != apicontract.MusicBrainz {
				f.addPlugin(t, c.source, "1.0.0")
				subject = "plugin_release"
			}
			id := f.album(t, identTitle, c.source, answerBroken)
			f.settle(t, subject, map[string]string{id: "query_error"})

			key, release := [2]string{c.source, identTitle}, make(chan struct{})
			f.lookupAnswers.mu.Lock()
			f.answers[key], f.hold[key] = c.answer, release
			f.lookupAnswers.mu.Unlock()
			f.clock.tick <- time.Unix(0, f.clock.now.Add(int64(25*time.Hour)))
			select {
			case <-f.entered:
			case <-time.After(20 * time.Second):
				t.Fatal("没有自动重试")
			}
			if got := f.sourceQueue(t); got[id] != "query_error" {
				t.Errorf("自动重试途中仍是查询出错，列表却是 %v", got)
			}
			f.dismiss(t, id)
			f.lookupAnswers.mu.Lock()
			delete(f.hold, key)
			f.lookupAnswers.mu.Unlock()
			close(release)
			f.clock.wait(t)
			before := f.lookups(c.source, identTitle)
			for range 2 {
				f.clock.advance(t, 25*time.Hour)
			}
			f.checkLookup(t, id, c.source, expectedLookup{conclusion: "unmatched", dismissed: true})
			if got := f.sourceQueue(t); len(got) != 0 {
				t.Errorf("已确认都不匹配的专辑又进了列表：%v", got)
			}
			if n := f.lookups(c.source, identTitle); n != before {
				t.Errorf("确认后又请求了 %d 次", n-before)
			}
		})
	}
}

func TestPostgreSQLExternalMatchByState(t *testing.T) {
	for name, states := range map[string][]externalMatchState{
		// 有一张查得通，“等待重试”才算这张自己的失败，不会因来源恢复而提前补查。
		"查询失败与没认出": {
			{"等待重试", answerFailing, "try_later", ""},
			{"查询出错", answerBroken, "query_error", ""},
			{"没认出", "", "unmatched", "unmatched"},
		},
		"没查过、线索不足与有冲突": {
			{"线索不足", "", "done", ""},
			{"有冲突", answerConflict, "conflict", "conflict"},
			{"还没查", "", "unmatched", ""},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkExternalMatchStates(t, states)
		})
	}
}

// externalMatchState 是粘贴编号之前专辑的状态，conclusion 为空表示 MusicBrainz 还没有结论。
type externalMatchState struct{ title, answer, status, conclusion string }

// 粘贴编号的专辑先预览再写入，之后不再自动查询；撤销后回到原来的结论并重新排队。
func checkExternalMatchStates(t *testing.T, states []externalMatchState) {
	t.Helper()
	const mb = apicontract.MusicBrainz
	f := newLookupFixture(t)
	ids, editions, want := make([]string, len(states)), make([]string, len(states)), map[string]string{}
	paste := func(i int, suffix string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		body := map[string]string{"entity": "release", "source": mb, "external_id": editions[i]}
		h := idempotencyHeader(uuid.New())
		for k, v := range headers {
			h[k] = v
		}
		return f.request(t, http.MethodPost, curationBase+"/releases/"+ids[i]+"/external-match"+suffix, body, &f.admin, h)
	}
	for i, s := range states {
		editions[i] = f.edition(s.title + "的版本")
		switch s.title {
		case "还没查":
			continue
		case "线索不足":
			ids[i] = f.unnamed(t, s.title)
		default:
			ids[i] = f.album(t, s.title, mb, s.answer)
		}
		want[ids[i]] = s.status
	}
	f.settle(t, "release", want)
	for i, s := range states {
		if s.title == "还没查" {
			ids[i] = f.album(t, s.title, mb, "")
		}
	}

	operations, requests := make([]string, len(states)), make([]int, len(states))
	for i, s := range states {
		if got := conclusion(f.details(t, ids[i]), mb); got != s.conclusion {
			t.Fatalf("%s：粘贴前的结论 %q", s.title, got)
		}
		requests[i] = f.lookups(mb, s.title)
		for _, suffix := range []string{"/preview", ""} {
			response := paste(i, suffix, nil)
			var out curation.ExternalMatchResult
			if response.Code != http.StatusOK {
				t.Fatalf("%s：粘贴编号%s HTTP %d", s.title, suffix, response.Code)
			}
			requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &out))
			if out.MatchedMBID != editions[i] || out.Level != "release" {
				t.Fatalf("%s：粘贴编号%s 返回 %+v", s.title, suffix, out)
			}
			operations[i] = out.OperationID
		}
		if got := conclusion(f.details(t, ids[i]), mb); got != "matched" {
			t.Errorf("%s：粘贴后的结论 %q", s.title, got)
		}
	}
	if got := f.sourceQueue(t); len(got) != 0 {
		t.Errorf("粘贴编号后都应离开待处理：%v", got)
	}
	f.forget(t)
	f.clock.advance(t, 25*time.Hour)
	f.clock.advance(t, 25*time.Hour)
	for i, s := range states {
		if n := f.lookups(mb, s.title); n != requests[i] {
			t.Errorf("%s：粘贴编号后又按名字查了 %d 次", s.title, n-requests[i])
		}
		for language, message := range map[string]string{
			"zh-CN": "当前 MusicBrainz 匹配结果已变化。请刷新列表。",
			"en":    "The MusicBrainz match results have changed. Refresh the list.",
		} {
			for _, suffix := range []string{"/preview", ""} {
				response := paste(i, suffix, map[string]string{"X-ROOMusic-Locale": language})
				var failure struct {
					Error struct{ Code, Message string }
				}
				requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &failure))
				if response.Code != http.StatusConflict || failure.Error.Code != "item_stale" || failure.Error.Message != message {
					t.Errorf("%s：已有对应时再粘贴%s，HTTP %d %+v", s.title, suffix, response.Code, failure)
				}
			}
		}
	}

	for i, s := range states {
		f.undo(t, operations[i])
		if got := conclusion(f.details(t, ids[i]), mb); got != s.conclusion {
			t.Errorf("%s：撤销粘贴后的结论 %q，期望 %q", s.title, got, s.conclusion)
		}
		want[ids[i]] = s.status
	}
	b3RequireCount(t, f.integrationTestApplication, 0, `SELECT count(*) FROM curation_release_match_results WHERE source='musicbrainz' AND status='matched'`)
	f.settle(t, "release", want)
	for i, s := range states {
		if s.title != "线索不足" && f.lookups(mb, s.title) == requests[i] {
			t.Errorf("%s：撤销粘贴后没有重新查询", s.title)
		}
	}
}

func TestPostgreSQLExternalMatchRefusedOnceSettled(t *testing.T) {
	const mb = apicontract.MusicBrainz
	f := newLookupFixture(t)
	selected, dismissed := "已选定版本", "已确认都不匹配"
	ids := map[string]string{
		selected:  f.album(t, selected, mb, answerConflict),
		dismissed: f.album(t, dismissed, mb, answerBroken),
	}
	f.settle(t, "release", map[string]string{ids[selected]: "conflict", ids[dismissed]: "query_error"})
	for _, result := range f.details(t, ids[selected]).Results {
		var candidates []program.Candidate
		requireCurationOK(t, json.Unmarshal(result.Candidates, &candidates))
		requireStewardAPIStatus(t, f.post(t, ids[selected], "match-selection",
			curation.MatchChoice{Source: result.Source, SnapshotID: result.SnapshotID, ExternalID: candidates[0].ExternalID}), http.StatusOK)
	}
	b3RequireCount(t, f.integrationTestApplication, 1, `SELECT count(*) FROM curation_release_match_results WHERE release_id=$1 AND selection IS NOT NULL`, ids[selected])
	f.dismiss(t, ids[dismissed])
	for title, id := range ids {
		for language, message := range map[string]string{
			"zh-CN": "当前 MusicBrainz 匹配结果已变化。请刷新列表。",
			"en":    "The MusicBrainz match results have changed. Refresh the list.",
		} {
			for _, suffix := range []string{"/preview", ""} {
				headers := idempotencyHeader(uuid.New())
				headers["X-ROOMusic-Locale"] = language
				response := f.request(t, http.MethodPost, curationBase+"/releases/"+id+"/external-match"+suffix,
					map[string]string{"entity": "release", "source": mb, "external_id": f.edition(title)}, &f.admin, headers)
				requireAPIError(t, response, http.StatusConflict, "item_stale")
				if !strings.Contains(response.Body.String(), message) {
					t.Errorf("%s：粘贴编号%s 的提示 %s", title, suffix, response.Body)
				}
			}
		}
	}
}

func TestPostgreSQLAutomaticMatchRevert(t *testing.T) {
	const mb = apicontract.MusicBrainz
	f := newLookupFixture(t)
	titles := []string{"还没查", "查询出错", "没认出"}
	first := map[string]string{titles[1]: answerBroken}
	ids := map[string]string{}
	for _, title := range titles[1:] {
		ids[title] = f.album(t, title, mb, first[title])
	}
	unnamed := f.unnamed(t, "线索不足")
	f.settle(t, "release", map[string]string{ids[titles[1]]: "query_error", ids[titles[2]]: "unmatched", unnamed: "done"})
	ids[titles[0]] = f.album(t, titles[0])
	ids["线索不足"] = unnamed
	mustExec(t, f.integrationTestApplication, `UPDATE releases SET artist=$2,album_artist=$2 WHERE id=$1`, unnamed, identArtist)
	mustExec(t, f.integrationTestApplication, `UPDATE tracks SET artist=$2 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, unnamed, identArtist)
	refreshFixtureLayers(t, f.integrationTestApplication, unnamed)
	want := map[string]string{}
	for title, id := range ids {
		f.set(mb, title, answerMatch)
		want[id] = "matched"
	}
	f.forget(t)
	requireStewardAPIStatus(t, f.post(t, ids[titles[2]], "recheck", nil), http.StatusAccepted)
	f.clock.advance(t, 25*time.Hour)
	f.settle(t, "release", want)

	for title, id := range ids {
		details := f.details(t, id)
		i := slices.IndexFunc(details.Results, func(r curation.ReleaseMatchResult) bool { return r.Source == mb })
		if i < 0 || details.Results[i].OperationID == nil {
			t.Fatalf("%s：自动匹配没有留下操作编号：%+v", title, details.Results)
		}
		f.undo(t, *details.Results[i].OperationID)
		if details := f.details(t, id); conclusion(details, mb) != "" || matchSource(t, details, mb).Unresolved != nil {
			t.Errorf("%s：撤销自动匹配后应回到还没查：%+v", title, details)
		}
		want[id] = "unmatched"
	}
	f.settle(t, "release", want)
	for title, id := range ids {
		if got := conclusion(f.details(t, id), mb); got != "unmatched" {
			t.Errorf("%s：撤销过的发行不能再自动对上，重查后的结论 %q", title, got)
		}
	}
	b3RequireCount(t, f.integrationTestApplication, 0, `SELECT count(*) FROM curation_release_match_results WHERE status='matched'`)
}

func TestPostgreSQLBackgroundQueueSourceNames(t *testing.T) {
	const mb = apicontract.MusicBrainz
	for _, c := range []struct {
		name, subject, source, answer, reason, want string
		healthy                                     bool
	}{
		{"MusicBrainz 限流", "release", mb, answerLimited, "rate_limited", "MusicBrainz", false},
		{"插件连不上", "plugin_release", identSecond, answerFailing, "source_unavailable", "第二档案源", false},
		{"只有这张失败", "plugin_release", identSecond, answerFailing, "waiting_for_retry", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newLookupFixture(t)
			if c.source != mb {
				f.addPlugin(t, c.source, "1.0.0")
			}
			if c.healthy {
				healthy := f.album(t, "来源正常时查过的专辑")
				f.settle(t, c.subject, map[string]string{healthy: "unmatched"})
			}
			id := f.album(t, "等待中的专辑", c.source, c.answer)
			f.settle(t, c.subject, map[string]string{id: "try_later"})
			var body struct{ Items []backgroundQueue }
			getJSON(t, f.integrationTestApplication, &f.admin, "/api/v1/admin/background/queues", &body)
			found := false
			for _, row := range body.Items {
				name := ""
				if row.SourceName != nil {
					name = *row.SourceName
				}
				if row.ID == c.subject {
					found = true
					requireBackgroundState(t, row, map[bool]string{true: "paused", false: "waiting"}[c.want != ""], c.reason)
					if name != c.want || row.RetryAt == nil {
						t.Errorf("队列的来源名 %q、重试时间 %v，期望 %q", name, row.RetryAt, c.want)
					}
				} else if blocked := row.sourceBlocked(); blocked != (name != "") {
					t.Errorf("队列 %s 是否等来源 %t，来源名 %q", row.ID, blocked, name)
				}
			}
			if !found {
				t.Fatalf("后台队列缺少 %s", c.subject)
			}
		})
	}
}
