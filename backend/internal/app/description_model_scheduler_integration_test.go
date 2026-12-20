package app

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLDescriptionModelReferenceLinks(t *testing.T) {
	const groupPath = "/musicbrainz/ws/2/release-group/" + descriptionMBID
	const artistPath = "/musicbrainz/ws/2/artist/" + artistMediaMBID
	link := func(kind, address string) map[string]string { return map[string]string{"type": kind, "url": address} }
	for _, tc := range []struct {
		name      string
		linked    bool
		available bool
	}{
		{"发行组与艺人关系", true, true},
		{"MusicBrainz 暂不可用", true, false},
		{"没有发行组", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDescriptionFixture(t)
			f.enableWithSettings(t, map[string]any{"description_enabled": false, "model_concurrency": 1})
			if tc.linked {
				linkDescriptionGroup(t, f.curationFixture, descriptionMBID)
			}
			if tc.available && tc.linked {
				linkArtistMedia(t, f.application, f.artist, artistMediaMBID)
			}
			if !tc.available {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, f.endpoint+"/_mock/scenarios/musicbrainz",
					strings.NewReader(`{"scenario":"unavailable","retry_after":60}`))
				requireCurationOK(t, err)
				res, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
				requireCurationOK(t, err)
				res.Body.Close()
				if res.StatusCode != http.StatusOK {
					t.Fatalf("设置 MusicBrainz 故障 HTTP %d", res.StatusCode)
				}
			}
			f.start(t)
			q, id := f.next(t, false), f.pending(t, "release")
			row := descriptionQuestion(t, q, id)
			if tc.available && tc.linked {
				requireDescriptionField(t, row, "release_group_mbid", descriptionMBID)
				requireDescriptionField(t, row, "reference_links", []map[string]string{
					link("wikipedia", "https://zh.wikipedia.org/wiki/%E6%BD%AE%E7%BA%BF%E4%BB%A5%E5%8C%97"),
					link("wikipedia", "https://en.wikipedia.org/wiki/North_of_the_Tide"),
					link("wikidata", "https://www.wikidata.org/wiki/Q910001"),
				})
			} else if _, ok := row["reference_links"]; ok {
				t.Errorf("应省略 reference_links，实际 %s", row["reference_links"])
			}
			f.shelve(t, q, id)

			q, id = f.next(t, false), f.pending(t, "artist")
			if tc.available && tc.linked {
				requireDescriptionField(t, descriptionQuestion(t, q, id), "reference_links", []map[string]string{
					link("wikipedia", "https://zh.wikipedia.org/wiki/%E7%BA%B8%E5%B1%BF%EF%BC%88%E4%BA%8C%E9%87%8D%E5%A5%8F%EF%BC%89"),
					link("wikipedia", "https://en.wikipedia.org/wiki/Paper_Islet_%28duo%29"),
					link("wikidata", "https://www.wikidata.org/wiki/Q900001"),
				})
			}
			f.shelve(t, q, id)

			calls := f.mockCalls(t, "musicbrainz")
			seen := func(path string, status int) bool {
				return slices.ContainsFunc(calls, func(call artistMockCall) bool {
					return call.Path == path && call.Status == status && strings.Contains(strings.Join(call.Query["inc"], " "), "url-rels")
				})
			}
			switch {
			case tc.linked && tc.available:
				if !seen(groupPath, http.StatusOK) || !seen(artistPath, http.StatusOK) {
					t.Errorf("应按发行组与艺人 MBID 请求 url-rels，实际 %+v", calls)
				}
			case tc.linked:
				if !seen(groupPath, http.StatusServiceUnavailable) {
					t.Errorf("应取得 MusicBrainz 不可用响应，实际 %+v", calls)
				}
			default:
				if len(calls) != 0 {
					t.Errorf("没有 MBID 时收到 MusicBrainz 请求 %+v", calls)
				}
			}
		})
	}
}

func TestPostgreSQLDescriptionModelAccountLanguages(t *testing.T) {
	for _, tc := range []struct {
		name   string
		locale any
		want   string
	}{
		{"英文", "en", "en"},
		{"简体中文", "zh-CN", "zh"},
		{"未设置", nil, "zh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDescriptionFixture(t)
			f.enableDescriptions(t)
			f.done(t)
			b3RequireCount(t, f.application, 2, "SELECT count(*)"+descriptionItems+" AND status='waiting_model' AND evidence->>'lang'='zh'")
			mustExec(t, f.application, `UPDATE users SET locale=$2 WHERE id=$1`, f.admin.id, tc.locale)
			f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
			for _, target := range []string{"release", "artist"} {
				q, id := f.next(t, false), f.pending(t, target)
				requireDescriptionField(t, descriptionQuestion(t, q, id), "lang", tc.want)
				f.shelve(t, q, id)
			}
			if tc.want == "en" {
				b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_pending_items old
 JOIN curation_pending_items fresh ON fresh.kind=old.kind AND coalesce(fresh.target_id,fresh.artist_id)=coalesce(old.target_id,old.artist_id)
 WHERE old.status='resolved' AND old.resolution='input_changed' AND old.evidence->>'lang'='zh' AND fresh.evidence->>'lang'='en'`)
			}
		})
	}
}

func TestPostgreSQLDescriptionModelExpiresOldLanguage(t *testing.T) {
	f := newDescriptionFixture(t)
	f.enable(t)
	f.enableDescriptions(t)
	f.done(t)
	app := f.application
	mustExec(t, app, "UPDATE users SET locale='en' WHERE id=$1", f.admin.id)
	for _, target := range []string{"release", "artist"} {
		old := f.item(t, f.pending(t, target))
		requireCurationOK(t, f.writer.ExpireWebItem(t.Context(), old))
		b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items old JOIN curation_pending_items fresh
 ON fresh.kind=old.kind AND coalesce(fresh.target_id,fresh.artist_id)=coalesce(old.target_id,old.artist_id)
 WHERE old.id=$1 AND old.status='resolved' AND old.resolution='input_changed' AND old.evidence->>'lang'='zh'
 AND fresh.status='waiting_model' AND fresh.evidence->>'lang'='en' AND fresh.xmin=old.xmin`, old.ID)
	}
}

func TestPostgreSQLDescriptionModelRetriesUnavailableSource(t *testing.T) {
	const path = "/description/unavailable"
	recovery := time.Now().UTC().Truncate(time.Second).Add(time.Minute)
	f := newDescriptionFixtureWithPages(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != path {
			return false
		}
		w.Header().Set("Retry-After", recovery.Format(http.TimeFormat))
		http.Error(w, "合成网页暂不可用", http.StatusServiceUnavailable)
		return true
	})
	f.clock.now.Store(recovery.Add(-time.Minute).UnixNano())
	f.enableWithSettings(t, map[string]any{"description_enabled": true, "model_concurrency": 1})
	requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, descriptionState("album_description", f.a)))
	q, id := f.next(t, false), f.pending(t, "release")
	requireDescriptionItem(t, q, id)
	before := f.item(t, id)
	q.tool(t, "fetch_page", map[string]string{"url": f.endpoint + path})
	f.retry(t, id, "source_unavailable").complete(t)
	schedulerWait(t, "文字结束后释放本项", func() bool { return f.item(t, id).Status == "waiting_model" })
	queued := f.item(t, id)
	if queued.NextAttemptAt == nil || !queued.NextAttemptAt.Equal(recovery) || queued.EmptyCount != before.EmptyCount ||
		queued.ConversationID != "" || queued.SourceRetryCount != before.SourceRetryCount+1 {
		t.Fatalf("来源恢复时间应为 %v，且保留空答次数 %d，实际 %+v", recovery, before.EmptyCount, queued)
	}
	f.clock.now.Store(recovery.Add(-time.Second).UnixNano())
	f.noModelRequest(t)
	f.clock.now.Store(recovery.UnixNano())
	f.shelve(t, f.next(t, false), id)
}

func (f *descriptionFixture) waiting(t *testing.T, n int) {
	t.Helper()
	f.noModelRequest(t)
	b3RequireCount(t, f.application, n, "SELECT count(*)"+descriptionItems+
		" AND status='waiting_model' AND conversation_id IS NULL AND claimed_at IS NULL")
}

func (f *descriptionFixture) shelve(t *testing.T, q schedulerRequest, id string) {
	t.Helper()
	requireDescriptionItem(t, q, id)
	q.tool(t, "shelve_pending_item", map[string]string{"item_id": id, "reason": "缺少可核实的介绍"})
	schedulerWait(t, "搁置本项", func() bool { return f.item(t, id).Status == "shelved" })
}

func TestPostgreSQLDescriptionModelBackfillOnEnable(t *testing.T) {
	f := newDescriptionFixture(t)
	app := f.application
	ctx := t.Context()
	f.update(t, http.MethodPut, curationBase+"/sources/web_search", map[string]bool{"enabled": false})
	requireCurationOK(t, curation.SaveWorkState(ctx, app.database, descriptionState("album_description", f.a)))
	requireCurationOK(t, f.writer.BackfillDescriptions(ctx))
	b3RequireCount(t, app, 0, "SELECT count(*)"+descriptionItems)

	f.enableWithSettings(t, map[string]any{"description_enabled": true})
	schedulerWait(t, "与自动整理一起开启时补登发行", func() bool {
		return countRows(t, app, "SELECT count(*)"+descriptionItems) == 1
	})
	release := f.pending(t, "release")
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"description_enabled": false})
	requireCurationOK(t, curation.SaveWorkState(ctx, app.database, descriptionState("artist_media", f.artist)))
	requireCurationOK(t, f.writer.BackfillDescriptions(ctx))
	b3RequireCount(t, app, 1, "SELECT count(*)"+descriptionItems)
	if got := f.item(t, release); got.Status != "waiting_model" {
		t.Fatalf("关闭后未保留待领取的发行介绍 %+v", got)
	}
	items, err := f.writer.PeekModelKind(ctx, f.clock.options().Now(), 1, "", nil)
	requireCurationOK(t, err)
	if len(items) != 0 {
		t.Fatalf("关闭后通用领取仍能选中介绍项 %+v", items)
	}
	f.enableDescriptions(t)
	schedulerWait(t, "再次开启时补登关闭期间完成的艺人", func() bool {
		return countRows(t, app, "SELECT count(*)"+descriptionItems+" AND kind='artist_description'") == 1
	})
	f.waiting(t, 2)
}

func TestPostgreSQLDescriptionModelGates(t *testing.T) {
	f := newDescriptionFixture(t)
	f.done(t)
	const settings = curationBase + "/settings"
	// 修正、判断均已开启，补全默认关闭。
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
	f.waiting(t, 0)
	f.update(t, http.MethodPut, settings, map[string]bool{"enabled": false, "description_enabled": true})
	f.waiting(t, 0)
	f.update(t, http.MethodPut, settings, map[string]bool{"enabled": true, "description_paused": true})
	schedulerWait(t, "补全暂停时仍登记存量", func() bool {
		return countRows(t, f.application, "SELECT count(*)"+descriptionItems) == 2
	})
	f.waiting(t, 2)
	f.update(t, http.MethodPut, settings, map[string]bool{"paused": true, "description_paused": false})
	f.waiting(t, 2)
	f.update(t, http.MethodPut, settings, map[string]bool{"paused": false, "description_enabled": false})
	f.waiting(t, 2)
	f.enableDescriptions(t)
	f.shelve(t, f.next(t, false), f.pending(t, "release"))
	f.shelve(t, f.next(t, false), f.pending(t, "artist"))
}

func TestPostgreSQLDescriptionModelIndependentOfCorrection(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		enabled, paused, rejected bool
	}{
		{"关闭修正", false, false, false},
		{"手动暂停修正", true, true, false},
		{"拒绝率暂停修正", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDescriptionFixture(t)
			f.enableWithSettings(t, map[string]any{"correction_enabled": tc.enabled, "model_concurrency": 1})
			if tc.paused {
				f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"correction_paused": true})
			}
			if tc.rejected {
				// 先同步模型配置，避免首次配置时清空拒绝率暂停。
				f.progress(t)
				mustExec(t, f.application, `UPDATE curation_model_state SET correction_pause='correction_rejections' WHERE id`)
			}
			f.done(t)
			f.enableDescriptions(t)
			f.shelve(t, f.next(t, false), f.pending(t, "release"))
			f.shelve(t, f.next(t, false), f.pending(t, "artist"))
			if tc.rejected {
				b3RequireCount(t, f.application, 1, "SELECT count(*) FROM curation_model_state WHERE id AND correction_pause='correction_rejections'")
			}
		})
	}
}

func TestPostgreSQLDescriptionModelSearchUnavailable(t *testing.T) {
	f := newDescriptionFixture(t)
	const path = curationBase + "/sources/web_search"
	f.update(t, http.MethodPut, path, map[string]bool{"enabled": false})
	schedulerCorrectionScopes(t, f.schedulerFixture, 1)
	f.start(t)
	q := f.next(t, false)
	q.answerFill(t, correctionRequestItems(t, q, 1)[0])
	schedulerWait(t, "搜索关闭时修正仍能完成", func() bool {
		return countRows(t, f.application, `SELECT count(*) FROM curation_correction_scopes WHERE status='done'`) == 1
	})
	f.waiting(t, 2)
	f.stewardSettings(t, &f.admin, map[string]any{"search_source": "none"})
	f.update(t, http.MethodPut, path, map[string]bool{"enabled": true})
	f.waiting(t, 2)
	f.stewardSettings(t, &f.admin, map[string]any{"search_source": "searxng", "searxng_url": f.endpoint + "/searxng"})
	f.shelve(t, f.next(t, false), f.pending(t, "release"))
	f.shelve(t, f.next(t, false), f.pending(t, "artist"))
}

func TestPostgreSQLDescriptionModelEnablerChanged(t *testing.T) {
	f := newDescriptionFixture(t)
	other := f.application.createUser(t, "admin")
	f.stewardSettings(t, &other, map[string]any{
		"endpoint": f.endpoint + "/openai/chat/v1", "protocol": "openai", "model": "test-main",
		"search_source": "searxng", "searxng_url": f.endpoint + "/searxng",
	})
	requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, descriptionState("album_description", f.a)))
	f.enableWithSettings(t, map[string]any{"description_enabled": true, "model_concurrency": 1})
	q := f.next(t, false)
	id := f.pending(t, "release")
	requireDescriptionItem(t, q, id)
	original := f.item(t, id).ConversationID
	_, err := f.writer.SetSettings(t.Context(), other.id, true)
	requireCurationOK(t, err)
	q.tool(t, "shelve_pending_item", map[string]string{"item_id": id, "reason": "旧开启者的回答"})
	q = f.next(t, false)
	p := f.item(t, id)
	if p.ConversationID == original || p.Attempts != 0 {
		t.Fatalf("更换开启者后未重新领取 %+v", p)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM steward_conversations WHERE id=$1 AND user_id=$2`, p.ConversationID, other.id)
	f.shelve(t, q, id)
}

func TestPostgreSQLDescriptionModelPriority(t *testing.T) {
	f := newDescriptionFixture(t)
	f.enableWithSettings(t, map[string]any{"description_enabled": true, "model_concurrency": 1})
	f.pause(t)
	other, _ := seedCorrectionRelease(t, f.application, f.rootID, "重判目录", "重判专辑")
	_, op := historicalName(t, f.curationFixture, other)
	run := uuid.New()
	postRejudge(t, f.curationFixture, run, 0, 1)
	shadow := rejudgeShadow(t, f.curationFixture, run, op)
	schedulerCorrectionScopes(t, f.schedulerFixture, 1)
	mustExec(t, f.application, `UPDATE releases SET curation_confirmed=false WHERE id=$1`, f.a)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_stable_releases WHERE id=$1`, f.a)
	// 先登记艺人，确保发行优先不依赖插入顺序。
	requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, descriptionState("artist_media", f.artist)))
	requireCurationOK(t, curation.SaveWorkState(t.Context(), f.application.database, descriptionState("album_description", f.a)))
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]bool{"paused": false})
	q := f.next(t, false)
	q.answerFill(t, correctionRequestItems(t, q, 1)[0])
	var previous string
	for _, target := range []string{"release", "artist"} {
		id := f.pending(t, target)
		q = f.next(t, false)
		conversation := f.item(t, id).ConversationID
		if conversation == "" || conversation == previous {
			t.Fatalf("每个补全项应单独领取，得到会话 %q", conversation)
		}
		b3RequireCount(t, f.application, 1, "SELECT count(*)"+descriptionItems+" AND conversation_id=$1", conversation)
		previous = conversation
		f.shelve(t, q, id)
	}
	q = f.next(t, false)
	requireCurationRuleItems(t, q, shadow)
	q.answerItems(t, curation.VerificationInput{ItemID: shadow, Verdict: "undetermined", Reason: "历史资料不足"})
	modelWaitResolution(t, f.schedulerFixture, shadow, "rejudge_unchanged")
}

func TestPostgreSQLDescriptionModelInputChanged(t *testing.T) {
	f := newDescriptionFixture(t)
	f.enableDescriptions(t)
	f.done(t)
	rev := readReleaseDescription(t, f.curationFixture).Revision
	requireDescriptionEdit(t, putDescription(t, f.application, &f.admin, f.a, uuid.New(), rev, "已有人工介绍"), f.a, "manual", rev+1)
	linkArtistMedia(t, f.application, f.artist, artistMediaMBID)
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1})
	for _, target := range []string{"release", "artist"} {
		modelWaitResolution(t, f.schedulerFixture, f.pending(t, target), "input_changed")
	}
	b3RequireCount(t, f.application, 2, "SELECT count(*)"+descriptionItems+" AND conversation_id IS NULL AND claimed_at IS NULL")
	f.noModelRequest(t)
}

func TestPostgreSQLDescriptionModelDailyBudget(t *testing.T) {
	f := newDescriptionFixture(t)
	f.enableDescriptions(t)
	now := f.clock.options().Now()
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), now, 19000, 1000, 0, 0))
	f.done(t)
	f.enableWithSettings(t, map[string]any{"daily_token_limit": 20000, "model_concurrency": 1})
	f.waiting(t, 2)
	if p := f.progress(t); p.State != "limit_reached" || p.RetryAt == nil || !p.RetryAt.Equal(curation.NextBudgetDay(now)) {
		t.Fatalf("达到日限的进度 %+v", p)
	}
	f.clock.now.Add(int64(24 * time.Hour))
	q := f.next(t, false)
	id := f.pending(t, "release")
	requireDescriptionItem(t, q, id)
	if want := 20000 - modelWireInput(q.wire); want <= 0 || int64(q.outputLimit()) != want {
		t.Fatalf("输出上限 %d，期望日余量减输入 %d", q.outputLimit(), want)
	}
	q.inputTokens = 19993
	q.tool(t, "fetch_page", map[string]string{"url": f.endpoint + "/description/both"})
	schedulerWait(t, "补全用完当天预算后释放领取", func() bool { return f.progress(t).Running == 0 && f.item(t, id).Status == "waiting_model" })
	f.waiting(t, 2)
	if p := f.progress(t); p.State != "limit_reached" || p.Today.InputTokens != 19993 || p.Today.OutputTokens != 7 {
		t.Fatalf("补全共享日账错误 %+v", p)
	}
	f.clock.now.Add(int64(24 * time.Hour))
	f.shelve(t, f.next(t, false), id)
	f.shelve(t, f.next(t, false), f.pending(t, "artist"))
}

func TestPostgreSQLDescriptionModelRequestLimit(t *testing.T) {
	f := newDescriptionFixture(t)
	f.done(t)
	f.enableWithSettings(t, map[string]any{"description_enabled": true, "max_request_tokens": 1})
	schedulerWait(t, "超过单次请求上限的介绍应停项", func() bool {
		return countRows(t, f.application, "SELECT count(*)"+descriptionItems+" AND status='shelved' AND model_stop_code='content_too_long'") == 2
	})
	f.noModelRequest(t)
}

func TestPostgreSQLDescriptionModelUsageAndStepLimit(t *testing.T) {
	f := newDescriptionFixture(t)
	f.enableDescriptions(t)
	f.done(t)
	// 预置同日用量，验证单项和累计用量只作记录，仍可在每日预算内继续读取。
	mustExec(t, f.application, `INSERT INTO curation_pending_items(target_type,target_id,kind,status,rule_version,input_digest,evidence,item_tool_calls,item_tokens,resolved_at,resolution)
 VALUES('release',$1,'release_description','resolved',1,'历史','{}',392,1960000,now(),'input_changed')`, f.b)
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), f.clock.options().Now(), 1960000, 0, 0, 0))
	f.enableWithSettings(t, map[string]any{"model_concurrency": 1, "daily_token_limit": 3000000})
	id := f.pending(t, "release")
	conversation := ""
	fetch := func(q schedulerRequest) {
		t.Helper()
		q.inputTokens = 4993
		q.tool(t, "fetch_page", map[string]string{"url": f.endpoint + "/description/both"})
	}
	for i := range 24 {
		q := f.next(t, false)
		if i == 0 {
			requireDescriptionItem(t, q, id)
			conversation = f.item(t, id).ConversationID
		}
		if i == 8 {
			if got := f.item(t, id); got.ItemToolCalls != 8 || got.ItemTokens != 40000 || got.Status != "in_progress" {
				t.Fatalf("第八次读取后应已累计 4 万 token 且仍在运行，实际 %+v", got)
			}
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM (SELECT sum(item_tool_calls) calls,sum(item_tokens) tokens FROM curation_pending_items WHERE kind='release_description') usage WHERE calls=400 AND tokens=2000000`)
		}
		fetch(q)
	}
	last := f.next(t, false)
	// 在最后一次回复前订阅，避免前 24 步的工具事件占满实时通道。
	sub := f.application.app.steward.Subscribe(conversation, 0)
	if sub == nil {
		t.Fatal("补全会话没有事件订阅")
	}
	defer sub.Close()
	fetch(last)
	if end := schedulerEnd(t, sub); end != runtime.EndStepLimit {
		t.Fatalf("第 25 步结束原因 %s", end)
	}
	if got := f.item(t, id); got.ItemToolCalls != 25 || got.ItemTokens != 125000 {
		t.Fatalf("25 步用量不符 %+v", got)
	}
	f.shelve(t, f.next(t, false), f.pending(t, "artist"))
}
