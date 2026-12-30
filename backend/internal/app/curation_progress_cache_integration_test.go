package app

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/shortcache"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/playback"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

const backgroundQueuesPath = "/api/v1/admin/background/queues"

// expireProgressCache 发一次不改任何数据的整理管理写请求，让整理进度与后台队列的缓存失效。
// 用例绕过接口直接改了计数或重试状态，要立即从接口读新值时先调用。
func expireProgressCache(t *testing.T, app *integrationTestApplication, admin *integrationTestUser) {
	t.Helper()
	requireAPIError(t, app.request(t, http.MethodPost, correctionAPI+"/revert", map[string]string{"scope": "unknown"}, admin, nil),
		http.StatusBadRequest, "invalid_input")
}

func backgroundQueueRow(t *testing.T, rows []backgroundQueue, id string) backgroundQueue {
	t.Helper()
	i := slices.IndexFunc(rows, func(row backgroundQueue) bool { return row.ID == id })
	if i < 0 {
		t.Fatalf("后台队列缺少 %s：%+v", id, rows)
	}
	return rows[i]
}

func readBackgroundQueues(t *testing.T, app *integrationTestApplication, admin *integrationTestUser) []backgroundQueue {
	t.Helper()
	var body struct{ Items []backgroundQueue }
	getJSON(t, app, admin, backgroundQueuesPath, &body)
	return body.Items
}

// programStatusProbe 代替整理程序：状态由用例设定，QueueProgress 的次数就是后台队列真正读取的次数。
type programStatusProbe struct {
	sources *curation.Sources
	state   atomic.Value
	loads   atomic.Int32
	started chan struct{}
	hold    chan struct{}
}

func (p *programStatusProbe) State() string { return p.state.Load().(string) }
func (*programStatusProbe) CurrentBatch() (string, time.Time, int, bool) {
	return "", time.Time{}, 0, false
}
func (*programStatusProbe) LastPassFinishedAt() *time.Time { return nil }

func (p *programStatusProbe) QueueProgress(ctx context.Context) (queues curation.ProgramQueues, err error) {
	p.loads.Add(1)
	if p.hold != nil {
		p.started <- struct{}{}
		<-p.hold
	}
	for i, id := range curation.ProgramQueueSubjects {
		queues[i] = curation.QueueProgress{ID: id, State: p.State(), Remaining: 1}
		if id == "plugin_release" && len(p.sources.PluginIDs(sources.AlbumSearch)) == 0 {
			queues[i].State = "disabled"
		}
	}
	return queues, ctx.Err()
}

type analysisProgressProbe struct {
	playback.AnalysisProgressProvider
}

func (analysisProgressProbe) LoadQueueProgress(context.Context) (playback.AnalysisProgress, playback.AnalysisCounts, error) {
	return playback.AnalysisProgress{}, playback.AnalysisCounts{}, nil
}

func newBackgroundQueuesProbe(f *curationFixture) (*backgroundQueues, *programStatusProbe) {
	gate := curation.NewSources(f.application.database)
	status := &programStatusProbe{sources: gate}
	status.state.Store("idle")
	return &backgroundQueues{writer: f.writer, sources: gate, program: status, analysis: analysisProgressProbe{},
		model: model.NewScheduler(f.application.database, f.writer, gate, nil, nil, model.Options{}),
		rows:  shortcache.Cache[[]backgroundQueue]{TTL: curation.ProgressCacheTTL}}, status
}

func startSyntheticScan(t *testing.T, app *integrationTestApplication) string {
	t.Helper()
	id := uuid.New()
	mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at) VALUES($1,'running',now())`, id)
	return id
}

func finishSyntheticScan(t *testing.T, app *integrationTestApplication, id string) {
	t.Helper()
	mustExec(t, app, `UPDATE scan_runs SET status='succeeded',finished_at=clock_timestamp() WHERE id=$1`, id)
}

// 合成一行已安装的识别插件；程序内的登记由用例另外替换，两步之间就是“已提交、还没登记”。
func installSyntheticPlugin(t *testing.T, f *curationFixture, hash string) {
	t.Helper()
	mustExec(t, f.application, `INSERT INTO source_plugins(id,manifest,capabilities,sha256,wasm_hash,manifest_hash)
		VALUES('cache-demo','{"id":"cache-demo","name":"合成插件"}','["track_search","album_search","album_tracks"]',$1,$1,$1)
		ON CONFLICT(id) DO UPDATE SET sha256=excluded.sha256`, hash)
}

func syntheticPluginRegistration(hash string) []curation.SourceRegistration {
	return []curation.SourceRegistration{{PluginHash: hash, Declaration: sources.Declaration{ID: "plugin:cache-demo", Name: "合成插件",
		Capabilities: []sources.Capability{sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks}}}}
}

// 缓存键的标记：用户改得到的设置改了就变，后台自己的进展不变。
func TestPostgreSQLProgressCacheKeyInputs(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	gate := curation.NewSources(app.database)
	status := &programStatusProbe{sources: gate}
	status.state.Store("idle")
	key := func() string {
		t.Helper()
		k, err := f.writer.ProgressCacheKey(t.Context(), status, gate)
		requireCurationOK(t, err)
		return k
	}
	request := func(method, path string, body any) func() {
		return func() {
			t.Helper()
			requireStewardAPIStatus(t, app.request(t, method, path, body, &f.admin, nil), http.StatusOK)
		}
	}
	settings := func(name string, value any) func() {
		return request(http.MethodPut, curationBase+"/settings", map[string]any{name: value})
	}
	exec := func(query string, args ...any) func() {
		return func() { t.Helper(); mustExec(t, app, query, args...) }
	}
	var scan string
	previous := key()
	for _, step := range []struct {
		name    string
		change  func()
		changed bool
	}{
		{"打开自动整理", settings("enabled", true), true},
		{"暂停自动整理", settings("paused", true), true},
		{"继续自动整理", settings("paused", false), true},
		{"打开修正", settings("correction_enabled", true), true},
		{"暂停修正", settings("correction_paused", true), true},
		{"打开判断", settings("judgement_enabled", true), true},
		{"暂停判断", settings("judgement_paused", true), true},
		{"打开补全", settings("description_enabled", true), true},
		{"暂停补全", settings("description_paused", true), true},
		{"整理模型", settings("model", "整理专用模型"), true},
		{"每日上限", settings("daily_token_limit", 12345), true},
		{"单次发送上限", settings("max_request_tokens", 23456), true},
		{"单次回复上限", settings("max_output_tokens", 3456), true},
		{"模型并发", settings("model_concurrency", 3), true},

		{"第一次填管家设置", request(http.MethodPut, stewardBase+"/settings", map[string]string{"endpoint": "http://127.0.0.1:1", "protocol": "openai", "model": "甲"}), true},
		{"换管家模型", request(http.MethodPut, stewardBase+"/settings", map[string]string{"model": "乙"}), true},
		{"开启者降为成员", exec(`UPDATE users SET role='user' WHERE id=$1`, f.admin.id), true},
		{"开启者恢复管理员", exec(`UPDATE users SET role='admin' WHERE id=$1`, f.admin.id), true},
		{"开启者停用", exec(`UPDATE users SET disabled_at=now() WHERE id=$1`, f.admin.id), true},
		{"开启者恢复", exec(`UPDATE users SET disabled_at=NULL WHERE id=$1`, f.admin.id), true},

		{"停用来源", request(http.MethodPut, curationBase+"/sources/musicbrainz", map[string]bool{"enabled": false}), true},
		{"启用来源", request(http.MethodPut, curationBase+"/sources/musicbrainz", map[string]bool{"enabled": true}), true},
		{"填来源密钥", request(http.MethodPut, curationBase+"/sources/acoustid/keys/application", map[string]string{"key": "synthetic-key-1111"}), true},
		{"换来源密钥", request(http.MethodPut, curationBase+"/sources/acoustid/keys/application", map[string]string{"key": "synthetic-key-2222"}), true},
		{"删来源密钥", request(http.MethodDelete, curationBase+"/sources/acoustid/keys/application", nil), true},

		{"安装插件写库", func() { installSyntheticPlugin(t, f, "hash-1") }, true},
		{"登记插件", func() { gate.ReplacePlugins(syntheticPluginRegistration("hash-1")) }, true},
		{"升级插件写库", func() { installSyntheticPlugin(t, f, "hash-2") }, true},
		{"登记升级后的插件", func() { gate.ReplacePlugins(syntheticPluginRegistration("hash-2")) }, true},
		{"插件文件变化而停用", exec(`UPDATE source_plugins SET disabled_reason='hash_changed'`), true},
		{"删除插件写库", exec(`DELETE FROM source_plugins`), true},
		{"撤下插件登记", func() { gate.ReplacePlugins(nil) }, true},

		{"开始扫描", func() { scan = startSyntheticScan(t, app) }, true},
		{"程序察觉扫描", func() { status.state.Store("waiting_for_scan") }, true},
		{"扫描进展", func() {
			mustExec(t, app, `UPDATE scan_runs SET phase='counting',progress_ppm=7000,phase_completed=7,phase_total=1000,progress_updated_at=now() WHERE id=$1`, scan)
		}, false},
		{"扫描结束", func() { finishSyntheticScan(t, app, scan) }, true},
		{"程序继续", func() { status.state.Store("running") }, true},

		{"程序由运行转空闲", func() { status.state.Store("idle") }, false},
		{"程序由空闲转运行", func() { status.state.Store("running") }, false},
		{"模型暂停", exec(`INSERT INTO curation_model_state(id,config_key,pause_kind) VALUES(true,'合成配置','provider_quota')
			ON CONFLICT(id) DO UPDATE SET pause_kind=excluded.pause_kind`), false},
		{"修正自动暂停", exec(`UPDATE curation_model_state SET correction_pause='correction_rejections'`), false},
		{"今日用量", func() { requireCurationOK(t, f.writer.AddModelUsage(t.Context(), time.Now(), 10, 0, 0, 0)) }, false},
		{"排序基线", exec(`UPDATE curation_settings SET queue_baseline_at=now()+interval '1 day'`), false},
		{"普通成员的管家设置", exec(`INSERT INTO steward_user_settings(user_id) VALUES($1)`, f.ordinary.id), false},

		{"程序察觉停用", func() { status.state.Store("disabled") }, true},
		{"程序察觉暂停", func() { status.state.Store("paused") }, true},
	} {
		step.change()
		next := key()
		if (next != previous) != step.changed {
			t.Errorf("%s：标记改变=%t，期望 %t\n之前 %s\n之后 %s", step.name, next != previous, step.changed, previous, next)
		}
		previous = next
	}
	english, err := f.writer.ProgressCacheKey(i18n.WithLocale(t.Context(), i18n.En), status, gate)
	requireCurationOK(t, err)
	if english == previous {
		t.Error("不同语言应分开缓存")
	}
}

// 设置改了立即重读，没改就在 30 秒内复用；数据库先变、程序内晚一步跟上时，跟上之后再重读一次。
func TestPostgreSQLBackgroundQueuesCacheFollowsInputs(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	q, status := newBackgroundQueuesProbe(f)
	loads := int32(0)
	check := func(step string, reads int32, id, state, reason string) {
		t.Helper()
		loads += reads
		// 第二次读不论结果如何都用缓存。
		for range 2 {
			rows, err := q.load(t.Context())
			requireCurationOK(t, err)
			requireBackgroundState(t, backgroundQueueRow(t, rows, id), state, reason)
		}
		if n := status.loads.Load(); n != loads {
			t.Fatalf("%s：共读取 %d 次，期望 %d", step, n, loads)
		}
	}
	check("第一次读", 1, "release", "idle", "")
	status.state.Store("running")
	check("程序转为运行", 0, "release", "idle", "")
	status.state.Store("idle")

	scan := startSyntheticScan(t, f.application)
	check("扫描已开始、程序还没察觉", 1, "release", "idle", "")
	status.state.Store("waiting_for_scan")
	check("程序察觉扫描", 1, "release", "waiting", "waiting_for_scan")
	finishSyntheticScan(t, f.application, scan)
	check("扫描已结束、程序还没察觉", 1, "release", "waiting", "waiting_for_scan")
	status.state.Store("running")
	check("程序继续", 1, "release", "running", "")

	mustExec(t, f.application, `INSERT INTO curation_source_settings(source,enabled,updated_by) VALUES('plugin:cache-demo',true,$1)`, f.admin.id)
	check("还没安装插件", 1, "plugin_release", "disabled", "source_off")
	installSyntheticPlugin(t, f, "hash-1")
	check("插件已提交、还没登记", 1, "plugin_release", "disabled", "source_off")
	q.sources.ReplacePlugins(syntheticPluginRegistration("hash-1"))
	check("插件登记完", 1, "plugin_release", "running", "")
	mustExec(t, f.application, `DELETE FROM source_plugins`)
	check("插件已删除、还没撤下", 1, "plugin_release", "disabled", "source_off")
	q.sources.ReplacePlugins(nil)
	// 输入与安装插件之前完全相同，沿用那时读到的结果。
	check("插件撤下", 0, "plugin_release", "disabled", "source_off")

	q.rows.Invalidate()
	check("整理管理写请求之后", 1, "release", "running", "")
}

func TestPostgreSQLBackgroundQueuesCoalesceRequests(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	q, status := newBackgroundQueuesProbe(f)
	const requests = 10
	status.started, status.hold = make(chan struct{}, requests), make(chan struct{})
	ctx, leave := context.WithCancel(t.Context())
	first := make(chan error, 1)
	go func() { _, err := q.load(ctx); first <- err }()
	<-status.started
	var group sync.WaitGroup
	for range requests - 1 {
		group.Go(func() {
			rows, err := q.load(t.Context())
			if err != nil || len(rows) != 14 {
				t.Errorf("并发读取得到 %d 行，错误 %v", len(rows), err)
			}
		})
	}
	// 让其余请求都等在同一次读取上，再让发起者离开。
	select {
	case <-status.started:
		t.Error("并发请求各自读取了一遍")
	case <-time.After(300 * time.Millisecond):
	}
	leave()
	close(status.hold)
	group.Wait()
	requireCurationOK(t, <-first)
	if n := status.loads.Load(); n != 1 {
		t.Fatalf("%d 个并发请求读取 %d 次，期望一次", requests, n)
	}
}

// 计数在有效期内复用，超过其他短时缓存的 5 秒也不重查；后台队列接口与管家工具用同一份。
func TestPostgreSQLBackgroundQueuesSharedWithSteward(t *testing.T) {
	f := newCurationFixture(t)
	chat := newStewardAPIFixture(t, f.application, f.admin)
	f.enable(t)
	release, _ := seedCorrectionRelease(t, f.application, f.rootID, "缓存目录", "缓存专辑")
	projectCorrections(t, f.application, release)
	conversation := chat.conversation(t, "steward")
	fromSteward := func() int64 {
		t.Helper()
		response := chat.ask(t, conversation, "api_get_background_queues", map[string]any{})
		event := stewardAPIEvent(t, response, func(e runtime.Event) bool { return e.ToolFinished != nil })
		if event.ToolFinished.Status != "succeeded" {
			t.Fatalf("管家读取后台队列失败：%s", event.ToolFinished.Output)
		}
		var body struct{ Items []backgroundQueue }
		requireCurationOK(t, json.Unmarshal(event.ToolFinished.Output, &body))
		return backgroundQueueRow(t, body.Items, "correction").Remaining
	}
	fromPage := func() int64 {
		t.Helper()
		return backgroundQueueRow(t, readBackgroundQueues(t, f.application, &f.admin), "correction").Remaining
	}
	check := func(step string, want int64) {
		t.Helper()
		if page, steward, progress := fromPage(), fromSteward(), int64(correctionProgress(t, f).Waiting); page != want || steward != want || progress != want {
			t.Fatalf("%s：后台队列 %d、管家 %d、整理进度 %d，期望都是 %d", step, page, steward, progress, want)
		}
	}
	check("开始", 1)
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='done',finished_at=now()`)
	time.Sleep(5*time.Second + 100*time.Millisecond)
	check("后台做完一项，过了 5 秒", 1)
	expireProgressCache(t, f.application, &f.admin)
	// 管家先读，页面随后读到的是管家读出的同一份。
	if n := fromSteward(); n != 0 {
		t.Fatalf("失效后管家读到剩余 %d", n)
	}
	mustExec(t, f.application, `UPDATE curation_correction_scopes SET status='waiting',finished_at=NULL`)
	if n := fromPage(); n != 0 {
		t.Fatalf("页面没有用管家刚读的结果，剩余 %d", n)
	}
	expireProgressCache(t, f.application, &f.admin)
	check("再次失效", 1)
}

// 用户自己的操作，下一次读到的就是新状态。配模型、装卸插件和扫描都不经过整理管理接口。
func TestPostgreSQLBackgroundQueuesShowOwnChanges(t *testing.T) {
	f := newPluginProgramFixture(t, http.NotFoundHandler())
	app := f.integrationTestApplication
	f.run(t)
	row := func(id string) backgroundQueue {
		t.Helper()
		return backgroundQueueRow(t, readBackgroundQueues(t, app, &f.admin), id)
	}
	configured := func() bool {
		t.Helper()
		var progress struct{ Model struct{ Configured bool } }
		getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
		return progress.Model.Configured
	}
	requireBackgroundState(t, row("correction"), "unconfigured", "model_missing")
	if configured() {
		t.Fatal("没配模型时整理进度应写明没配置")
	}
	requireStewardAPIStatus(t, app.request(t, http.MethodPut, stewardBase+"/settings",
		map[string]string{"endpoint": "http://127.0.0.1:1", "protocol": "openai", "model": "合成模型"}, &f.admin, nil), http.StatusOK)
	requireBackgroundState(t, row("correction"), "done", "")
	if !configured() {
		t.Error("配好模型后整理进度仍写没配置")
	}

	scan := startSyntheticScan(t, app)
	requireBackgroundState(t, row("correction"), "waiting", "waiting_for_scan")
	finishSyntheticScan(t, app, scan)
	requireBackgroundState(t, row("correction"), "done", "")

	requireBackgroundState(t, row("plugin_release"), "disabled", "source_off")
	f.addPlugin(t, identFirst, "1.0.0")
	requireBackgroundState(t, row("plugin_release"), "done", "")
	f.call(t, http.MethodDelete, pluginAPIBase+"/"+strings.TrimPrefix(identFirst, "plugin:"), nil, http.StatusNoContent)
	requireBackgroundState(t, row("plugin_release"), "disabled", "source_off")

	mustExec(t, app, `UPDATE users SET role='user' WHERE id=$1`, f.admin.id)
	other := app.createUser(t, "admin")
	requireBackgroundState(t, backgroundQueueRow(t, readBackgroundQueues(t, app, &other), "release"), "stopped", "enabler_unavailable")
}
