package app

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
)

const artistWebQueuePath = curationBase + "/artist-web-search"

func (f *artistWebSearchFixture) queue(t *testing.T, method string) curation.ArtistWebQueueStatus {
	t.Helper()
	r := f.application.request(t, method, artistWebQueuePath, nil, &f.admin, nil)
	want := http.StatusOK
	if method == http.MethodPost {
		want = http.StatusAccepted
	}
	if r.Code != want {
		t.Fatalf("队列 %s HTTP %d %s", method, r.Code, r.Body)
	}
	var q curation.ArtistWebQueueStatus
	requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), &q))
	return q
}

// fillArtistWeb 在不开调度器的夹具里代替调度器，把全库入队逐页跑完，返回页数。
func (f *artistWebSearchFixture) fillArtistWeb(t *testing.T, fill *curation.ArtistWebFill) int {
	t.Helper()
	for pages := 1; ; pages++ {
		more, err := f.writer.FillArtistWeb(t.Context(), fill)
		requireCurationOK(t, err)
		if !more {
			return pages
		}
		if pages > 100 {
			t.Fatal("全库入队超过 100 页仍未结束")
		}
	}
}

// waitArtistWebFilled 等调度器把全库入队跑完：入队进度两列清空。
func (f *artistWebSearchFixture) waitArtistWebFilled(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for programString(t, f.application, `SELECT (fill_actor IS NULL AND fill_after IS NULL)::text FROM curation_artist_web_queue`) != "true" {
		if time.Now().After(deadline) {
			t.Fatal("调度器 15 秒内没有完成全库入队")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f *artistWebSearchFixture) noModelRequest(t *testing.T) {
	t.Helper()
	select {
	case q := <-f.requests:
		t.Fatalf("收到不应发出的模型请求：%s", curationRulePrompt(t, q))
	case <-time.After(250 * time.Millisecond):
	}
}

func (f *artistWebSearchFixture) addNamedRelease(t *testing.T, artist string) string {
	t.Helper()
	release, _ := insertGroupedRelease(t, f.application, f.rootID, groupedRelease{
		title: "合成专辑 " + artist, artist: artist, tracks: []string{"present"},
	})
	track, _ := externalTrack(t, f.application, release)
	return track
}

func TestPostgreSQLArtistWebSearchAutomaticIsolation(t *testing.T) {
	// 程序轮仍执行普通资料查询。合成来源即时响应，让本例只验证网页查找是否被自动触发。
	f := newArtistWebSearchFixture(t, "identity", true, true, nil, WithCurationSources(
		sources.Options{Limiter: sources.NewLimiter(0, nil, nil)},
		coverartarchive.Options{Limiter: sources.NewLimiter(0, nil, nil), ManifestLimiter: sources.NewLimiter(0, nil, nil)},
		sources.Options{Limiter: sources.NewLimiter(0, nil, nil)},
	))
	f.configureMock(t)
	for _, name := range []string{"应保持未查找的艺人", webSearchArtistName, "历史等待艺人"} {
		track := f.addNamedRelease(t, name)
		// 模型从目录名核对专辑名；两者一致时，这批发行不会因修正标题再次识别。
		mustExec(t, f.application, `UPDATE tracks SET relative_path=$2 WHERE id=$1`, track, "合成专辑 "+name+"/01.flac")
	}
	publishSearch(t, f.application)
	legacy := f.artistID(t, webSearchArtistName)
	item := f.pendingArtist(t, legacy, webSearchArtistName)
	// 有会话的历史候选和仍在等待的历史项分别验证。
	conversation := modelConversation(t, f.curationFixture)
	mustExec(t, f.application, `UPDATE curation_pending_items SET status='in_progress',conversation_id=$2,claimed_at=now() WHERE id=$1`, item.ID, conversation)
	input, err := json.Marshal(webSearchIdentityProposal(item.ID, "musicbrainz", artistMediaMBID, "https://mock.example/artist"))
	requireCurationOK(t, err)
	id, err := f.writer.RecordSuggestion(t.Context(), curation.ModelException{
		PendingItemID: item.ID, Tool: "resolve_artist_identity", Input: input, ConversationID: &conversation,
		Preview: json.RawMessage(`{"changes":[{"after":{"name":"纸屿"}}]}`), Provider: "mock-model",
	})
	requireCurationOK(t, err)
	waiting := f.pendingArtist(t, f.artistID(t, "历史等待艺人"), "历史等待艺人")
	f.enable(t)
	f.clock.advance(t, time.Minute)
	f.clock.advance(t, time.Minute)
	if got := f.status(t, legacy, "waiting_human", 1).Candidates[0].ExceptionID; got != id {
		t.Fatalf("历史候选 %s，期望 %s", got, id)
	}
	ctx := curation.WithArtistWebActor(t.Context(), f.admin.id)
	ready, err := f.writer.PeekModelKind(ctx, f.clock.options().Now(), 10, string(model.ArtistWeb), []string{})
	requireCurationOK(t, err)
	if len(ready) != 0 || f.item(t, waiting.ID).ConversationID != "" {
		t.Fatalf("新调度器领取了历史项：%+v", ready)
	}
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_pending_items WHERE kind='artist_identity'`)
	if len(f.mockCalls(t, "musicbrainz")) == 0 {
		t.Fatal("自动整理应查询合成发行")
	}
	if calls := f.mockCalls(t, "searxng"); len(calls) != 0 {
		t.Fatalf("未手动启动时有网页出站请求：%+v", calls)
	}
}

func TestPostgreSQLArtistWebSearchOrderedQueue(t *testing.T) {
	f := newControlledArtistWebSearch(t, nil)
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]int{"model_concurrency": 1})
	app := f.application
	for _, name := range []string{"普通专辑甲", "普通专辑乙", "已有对应的艺人", "已合并的艺人", "已查完且没有变化"} {
		f.addNamedRelease(t, name)
	}
	compilation, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{
		title: "合成合辑", tracks: []string{"present", "present", "present"},
	})
	mustExec(t, app, `UPDATE tracks t SET artist=(ARRAY['合辑甲','合辑乙','合辑丙'])[t.position] FROM media m WHERE m.id=t.medium_id AND m.release_id=$1`, compilation)
	publishSearch(t, app)
	albumArtists := []string{f.artistID(t, "普通专辑甲"), f.artistID(t, "普通专辑乙")}
	trackArtists := []string{f.artistID(t, "合辑甲"), f.artistID(t, "合辑乙"), f.artistID(t, "合辑丙")}
	slices.Sort(albumArtists)
	slices.Sort(trackArtists)
	linked := f.artistID(t, "已有对应的艺人")
	linkArtistMedia(t, app, linked, artistMediaMBID)
	merged := f.artistID(t, "已合并的艺人")
	merge := &artistMergeFixture{programFixture: &programFixture{curationFixture: f.curationFixture}}
	merge.manualMerge(t, linked, merged)
	unchanged := f.artistID(t, "已查完且没有变化")
	last := f.startArtist(t, unchanged)
	f.next(t, false).tool(t, "shelve_pending_item", map[string]string{"item_id": last.ID, "reason": "没有身份候选"})
	f.waitArtistResolution(t, last.ID, "no_result")

	start := f.queue(t, http.MethodPost)
	if start.State != "running" {
		t.Errorf("全量开始后队列 %+v，期望运行中", start)
	}
	// 请求只登记入队任务，由调度器后台分页入队。
	f.waitArtistWebFilled(t)
	if filled := f.queue(t, http.MethodGet); filled.Generation != start.Generation || filled.Total != 5 {
		t.Errorf("全量入队 %+v，期望共五位", filled)
	}
	q := f.next(t, false)
	repeat := f.queue(t, http.MethodPost)
	f.waitArtistWebFilled(t)
	if refilled := f.queue(t, http.MethodGet); repeat.Generation != start.Generation || repeat.Total != 5 || refilled.Generation != start.Generation || refilled.Total != 5 {
		t.Errorf("重复启动改变队列：开始 %+v，重复 %+v，重新入队后 %+v", start, repeat, refilled)
	}
	want := append(albumArtists, trackArtists...)
	for i, artist := range want {
		item := f.artistItem(t, artist)
		requireCurationRuleItems(t, q, item.ID)
		status := f.status(t, artist, "running", 0)
		if status.Queue == nil || status.Queue.Position != i+1 || status.Queue.Total != 5 {
			t.Errorf("领取第 %d 位时队列位置 %+v", i+1, status.Queue)
		}
		q.tool(t, "shelve_pending_item", map[string]string{"item_id": item.ID, "reason": "没有身份候选"})
		f.waitArtistResolution(t, item.ID, "no_result")
		if i+1 < len(want) {
			q = f.next(t, false)
		}
	}
	f.noModelRequest(t)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_pending_items WHERE artist_id IN ($1,$2)`, linked, merged)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE artist_id=$1`, unchanged)
}

func TestPostgreSQLArtistWebSearchQueueAcrossPages(t *testing.T) {
	f := newArtistWebSearchFixture(t, "", false, false, nil)
	f.configureMock(t)
	const count = 401
	for i := range count + 1 {
		f.addNamedRelease(t, fmt.Sprintf("分页艺人 %03d", i))
	}
	publishSearch(t, f.application)
	linked := f.artistID(t, "分页艺人 000")
	linkArtistMedia(t, f.application, linked, artistMediaMBID)
	queue := f.queue(t, http.MethodPost)
	// 请求立即返回：只把队列置为运行中，不在请求事务里入队。
	if queue.State != "running" || queue.Total != 0 {
		t.Fatalf("全库开始后队列为 %+v，期望运行中且尚未入队", queue)
	}
	requireArtistWebBackgroundRow(t, f, "running", 0)
	fill := &curation.ArtistWebFill{}
	if pages := f.fillArtistWeb(t, fill); pages != 3 {
		t.Errorf("401 位候选分了 %d 页，期望每页 200 位共 3 页", pages)
	}
	queue = f.queue(t, http.MethodGet)
	if queue.Total != count || queue.Queued != count {
		t.Fatalf("全库队列为 %+v，期望 %d 位未对应艺人均等待", queue, count)
	}
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_artist_web_queue WHERE fill_actor IS NULL AND fill_after IS NULL`)
	b3RequireCount(t, f.application, count, `SELECT count(DISTINCT p.artist_id)
 FROM curation_pending_items p JOIN artist_profiles a ON a.artist_id=p.artist_id
 WHERE p.artist_web_generation=$1 AND p.kind='artist_identity' AND p.status='waiting_model'
   AND p.artist_web_priority=0 AND length(p.input_digest)=64
   AND a.effective_display_name LIKE '分页艺人 %' AND p.artist_id<>$2
   AND p.evidence->'names' ? a.effective_display_name
   AND p.evidence->'albums'->0->>'name'='合成专辑 '||a.effective_display_name`, queue.Generation, linked)

	repeat := f.queue(t, http.MethodPost)
	f.fillArtistWeb(t, fill)
	if again := f.queue(t, http.MethodGet); repeat.Generation != queue.Generation || again.Generation != queue.Generation || again.Total != count || again.Queued != count {
		t.Errorf("重复入队改变了队列，首次 %+v，再次 %+v，入队后 %+v", queue, repeat, again)
	}
	b3RequireCount(t, f.application, count, `SELECT count(*) FROM curation_pending_items WHERE artist_web_generation=$1`, queue.Generation)
}

// R13b：全库入队按页单独提交并推进 fill_after；两页之间停止生效；新的 ArtistWebFill（模拟重启）从 fill_after 之后继续；
// 入队中重复开始从头重入且不产生重复项。
func TestPostgreSQLArtistWebSearchBackgroundFill(t *testing.T) {
	f := newArtistWebSearchFixture(t, "", false, false, nil)
	f.configureMock(t)
	const count = 450
	for i := range count {
		f.addNamedRelease(t, fmt.Sprintf("后台入队艺人 %03d", i))
	}
	publishSearch(t, f.application)
	candidates := artistWebFillCandidates(t, f)
	if len(candidates) != count {
		t.Fatalf("候选艺人 %d 位，期望 %d", len(candidates), count)
	}
	queued := func() int {
		t.Helper()
		return countRows(t, f.application, `SELECT count(*) FROM curation_pending_items WHERE artist_web_generation=(SELECT generation FROM curation_artist_web_queue) AND kind='artist_identity'`)
	}
	// filling 表示入队任务仍在：fill_actor 是发起人，fill_after 是已提交的最后一位（空串表示从头开始）；否则两列都已清空。
	requireFill := func(label string, filling bool, after string, total int) {
		t.Helper()
		var actor, at sql.NullString
		requireCurationOK(t, f.application.database.QueryRow(`SELECT fill_actor::text,fill_after::text FROM curation_artist_web_queue`).Scan(&actor, &at))
		if filling && (actor.String != f.admin.id || at.Valid != (after != "") || at.String != after) || !filling && (actor.Valid || at.Valid) {
			t.Fatalf("%s：入队进度 actor=%v after=%v，期望 filling=%t after=%q", label, actor, at, filling, after)
		}
		if got := queued(); got != total {
			t.Fatalf("%s：已入队 %d 位，期望 %d", label, got, total)
		}
		b3RequireCount(t, f.application, 0, `SELECT count(*) FROM (SELECT artist_id FROM curation_pending_items WHERE kind='artist_identity' GROUP BY artist_id HAVING count(*)>1) d`)
	}
	step := func(fill *curation.ArtistWebFill, wantMore bool) {
		t.Helper()
		more, err := f.writer.FillArtistWeb(t.Context(), fill)
		requireCurationOK(t, err)
		if more != wantMore {
			t.Fatalf("FillArtistWeb 返回 more=%t，期望 %t", more, wantMore)
		}
	}

	started := f.queue(t, http.MethodPost)
	if started.State != "running" || started.Total != 0 || started.Queued != 0 {
		t.Fatalf("全库开始后队列 %+v，期望运行中且未入队", started)
	}
	requireFill("开始后", true, "", 0)
	requireArtistWebBackgroundRow(t, f, "running", 0)

	first := &curation.ArtistWebFill{}
	step(first, true)
	requireFill("第一页", true, candidates[199], 200)
	if q := f.queue(t, http.MethodGet); q.State != "running" || q.Total != 200 {
		t.Errorf("第一页后队列 %+v，期望运行中且共 200 位", q)
	}
	requireArtistWebBackgroundRow(t, f, "running", 200)

	// 模拟进程重启：新的 ArtistWebFill 没有缓存，按库里的 fill_after 重新取候选，从其后继续。
	restarted := &curation.ArtistWebFill{}
	step(restarted, true)
	requireFill("重启后第二页", true, candidates[399], 400)

	// 两页之间停止：入队进度清空，后续页不再写入，原缓存的 ArtistWebFill 也不再推进。
	stopped := f.queue(t, http.MethodDelete)
	if stopped.State != "stopped" || stopped.Total != 400 {
		t.Fatalf("停止后队列 %+v，期望已停止且保留 400 位", stopped)
	}
	step(restarted, false)
	step(first, false)
	requireFill("停止后", false, "", 400)

	// 重新开始从头重入：已入队且输入未变的跳过，不产生重复项，补齐剩余的 50 位。
	resumed := f.queue(t, http.MethodPost)
	if resumed.State != "running" || resumed.Generation != started.Generation {
		t.Fatalf("接续后队列 %+v，开始时 %+v", resumed, started)
	}
	requireFill("接续开始", true, "", 400)
	step(restarted, true)
	requireFill("接续第一页", true, candidates[199], 400)
	// 入队中再次开始：fill_after 回到开头，从头重入。
	f.queue(t, http.MethodPost)
	requireFill("入队中重复开始", true, "", 400)
	if pages := f.fillArtistWeb(t, restarted); pages != 3 {
		t.Errorf("重复开始后分了 %d 页，期望 3 页", pages)
	}
	requireFill("全部入队", false, "", count)
	if q := f.queue(t, http.MethodGet); q.State != "running" || q.Total != count || q.Queued != count || q.Generation != started.Generation {
		t.Errorf("入队完成后队列 %+v，期望同一代共 %d 位等待", q, count)
	}
	step(restarted, false)
	requireArtistWebBackgroundRow(t, f, "running", count)
}

// artistWebFillCandidates 按入队顺序（艺人 UUID 升序）列出全库网页查找的候选。
func artistWebFillCandidates(t *testing.T, f *artistWebSearchFixture) []string {
	t.Helper()
	rows, err := f.application.database.Query(`SELECT a.id::text FROM artists a WHERE a.initial_name LIKE '后台入队艺人 %' ORDER BY a.id`)
	requireCurationOK(t, err)
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		requireCurationOK(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	requireCurationOK(t, rows.Err())
	return ids
}

// requireArtistWebBackgroundRow 读后台队列面板的艺人网页查找行。入队由用例直接调写入器推进，读之前先让缓存失效。
func requireArtistWebBackgroundRow(t *testing.T, f *artistWebSearchFixture, state string, remaining int64) {
	t.Helper()
	expireProgressCache(t, f.application, &f.admin)
	response := f.application.request(t, http.MethodGet, "/api/v1/admin/background/queues", nil, &f.admin, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("后台队列 HTTP %d %s", response.Code, response.Body)
	}
	var body struct{ Items []backgroundQueue }
	requireCurationOK(t, json.Unmarshal(response.Body.Bytes(), &body))
	for _, row := range body.Items {
		if row.ID == "artist_web" {
			if row.State != state || row.Remaining != remaining {
				t.Errorf("后台队列艺人行 %+v，期望 state=%s remaining=%d", row, state, remaining)
			}
			return
		}
	}
	t.Fatalf("后台队列没有艺人网页查找行：%s", response.Body)
}

func TestPostgreSQLArtistWebSearchStopResume(t *testing.T) {
	f := newControlledArtistWebSearch(t, nil)
	f.update(t, http.MethodPut, curationBase+"/settings", map[string]int{"model_concurrency": 1})
	f.addNamedRelease(t, "先查的艺人")
	track := f.addNamedRelease(t, "后查的艺人")
	publishSearch(t, f.application)
	second := f.artistID(t, "后查的艺人")
	item := f.startArtist(t, f.artistID(t, "先查的艺人"))
	request := f.next(t, false)
	requireCurationRuleItems(t, request, item.ID)
	f.queue(t, http.MethodPost)
	f.waitArtistWebFilled(t)
	started := f.queue(t, http.MethodGet)
	queued := f.artistItem(t, second)
	if started.Queued != 1 || started.Running != 1 {
		t.Fatalf("停止前队列 %+v，期望一位在途、一位等待", started)
	}

	var commands sync.WaitGroup
	for _, method := range []string{http.MethodPost, http.MethodDelete, http.MethodPost, http.MethodDelete} {
		commands.Go(func() {
			r := f.application.request(t, method, artistWebQueuePath, nil, &f.admin, nil)
			if r.Code != http.StatusOK && r.Code != http.StatusAccepted {
				t.Errorf("并发队列 %s 返回 HTTP %d %s", method, r.Code, r.Body)
			}
		})
	}
	commands.Wait()
	stopped := f.queue(t, http.MethodDelete)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_artist_web_queue WHERE fill_actor IS NULL AND fill_after IS NULL`)
	if stopped.Generation != started.Generation || stopped.Total != 2 || stopped.State != "stopped" {
		t.Fatalf("并发启停后 %+v，开始时 %+v", stopped, started)
	}
	request.tool(t, "shelve_pending_item", map[string]string{"item_id": item.ID, "reason": "完成已出站的请求"})
	f.waitArtistResolution(t, item.ID, "no_result")
	if got := f.progress(t).Today; got.InputTokens != 13 || got.OutputTokens != 7 {
		t.Errorf("停止后的在途用量 %+v，期望 13+7", got)
	}
	f.noModelRequest(t)
	if got := f.item(t, queued.ID); got.Status != "waiting_model" || got.ConversationID != "" {
		t.Fatalf("等待项没有保留 %+v", got)
	}

	f.queue(t, http.MethodPost)
	f.waitArtistWebFilled(t)
	resumed := f.queue(t, http.MethodGet)
	if resumed.Generation != started.Generation || resumed.Total != 2 {
		t.Errorf("接续生成新队列：开始 %+v，接续 %+v", started, resumed)
	}
	request = f.next(t, false)
	requireCurationRuleItems(t, request, queued.ID)
	request.tool(t, "shelve_pending_item", map[string]string{"item_id": queued.ID, "reason": "第一轮没有候选"})
	f.waitArtistResolution(t, queued.ID, "no_result")
	mustExec(t, f.application, `UPDATE tracks SET title='本地曲目更新' WHERE id=$1`, track)
	refreshFixtureLayers(t, f.application)
	next := f.startArtist(t, second)
	if q := f.queue(t, http.MethodGet); q.Generation != resumed.Generation+1 || q.Total != 1 {
		t.Fatalf("上一代结清后应递增一代，原队列 %+v，新队列 %+v", resumed, q)
	}
	if next.InputDigest == queued.InputDigest || next.ItemTokens != 0 || next.ItemToolCalls != 0 {
		t.Errorf("输入变化时没有重新计次：原项 %+v，新项 %+v", queued, next)
	}
	f.next(t, false).tool(t, "shelve_pending_item", map[string]string{"item_id": next.ID, "reason": "再次检查没有候选"})
	f.waitArtistResolution(t, next.ID, "no_result")
}

func TestPostgreSQLArtistWebSearchConfiguration(t *testing.T) {
	f := newArtistWebSearchFixture(t, "", false, false, nil)
	const single = "/api/v1/artists/"
	path := single + f.addArtist(t, "配置测试艺人") + "/web-search"
	check := func(configured, canStart bool, code string) {
		t.Helper()
		var state curation.ArtistWebSearchStatus
		getJSON(t, f.application, &f.admin, path, &state)
		queue := f.queue(t, http.MethodGet)
		if state.Configured != configured || state.CanStart != canStart || queue.Configured != configured || queue.CanStart != canStart {
			t.Errorf("配置状态艺人=%+v 队列=%+v，期望 configured=%t can_start=%t", state, queue, configured, canStart)
		}
		if code != "" {
			for _, endpoint := range []string{path, artistWebQueuePath} {
				requireAPIError(t, f.application.request(t, http.MethodPost, endpoint, nil, &f.admin, nil), 409, code)
			}
		}
	}
	f.stewardSettings(t, &f.admin, map[string]any{"search_source": "searxng", "searxng_url": f.endpoint + "/searxng"})
	check(false, false, "model_not_configured")
	f.stewardSettings(t, &f.admin, map[string]any{
		"endpoint": f.endpoint + "/openai/v1", "protocol": "responses", "model": "mock-model", "search_source": "none",
	})
	check(false, false, "search_unconfigured")
	f.configureMock(t)
	f.update(t, http.MethodPut, curationBase+"/sources/web_search", map[string]bool{"enabled": false})
	check(true, false, "source_disabled")
	f.update(t, http.MethodPut, curationBase+"/sources/web_search", map[string]bool{"enabled": true})
	check(true, true, "")
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		requireAPIError(t, f.application.request(t, method, artistWebQueuePath, nil, &f.ordinary, nil), 403, "forbidden")
	}
	requireAPIError(t, f.application.request(t, http.MethodGet, single+uuid.New()+"/web-search", nil, &f.ordinary, nil), 403, "forbidden")
	if q := f.queue(t, http.MethodPost); q.State != "running" {
		t.Errorf("整理关闭时独立队列未启动：%+v", q)
	}
	f.fillArtistWeb(t, &curation.ArtistWebFill{})
	if q := f.queue(t, http.MethodGet); q.State != "running" || q.Total != 1 {
		t.Errorf("整理关闭时独立队列未入队：%+v", q)
	}
}
