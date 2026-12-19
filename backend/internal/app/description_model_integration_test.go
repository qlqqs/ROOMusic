package app

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const (
	descriptionModelSamples = "description-model"
	descriptionQueuePath    = curationBase + "/description-model"
	descriptionTitle        = "潮线以北"
)

type descriptionFixture struct {
	*artistWebSearchFixture
	artist string
}

func newDescriptionFixture(t *testing.T, run bool) *descriptionFixture {
	t.Helper()
	var base *artistWebSearchFixture
	if run {
		base = newControlledArtistWebSearch(t, descriptionPages)
	} else {
		base = newArtistWebSearchFixture(t, "", false, false, nil)
		base.configureMock(t)
	}
	f := &descriptionFixture{artistWebSearchFixture: base}
	f.a, _ = insertGroupedRelease(t, f.application, f.rootID, groupedRelease{title: descriptionTitle, artist: webSearchArtistName, year: 2024, tracks: []string{"present"}})
	publishSearch(t, f.application)
	f.artist = f.artistID(t, webSearchArtistName)
	f.done(t)
	return f
}

// 模型补全只处理程序已经查完、仍没有介绍的目标。
func (f *descriptionFixture) done(t *testing.T) {
	t.Helper()
	mustExec(t, f.application, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
 VALUES ('album_description',$1,1,'合成发行','done',false),('artist_media',$2,1,'合成艺人','done',false)
 ON CONFLICT(subject,target_id) DO UPDATE SET status='done',needs_work=false,next_attempt_at=NULL`, f.a, f.artist)
}

func (f *descriptionFixture) path(target string) string {
	if target == "artist" {
		return "/api/v1/artists/" + f.artist + "/description-model"
	}
	return "/api/v1/releases/" + f.a + "/description-model"
}

func (f *descriptionFixture) requestDescription(t *testing.T, method, path string, out any) {
	t.Helper()
	r := f.application.request(t, method, path, nil, &f.admin, nil)
	want := http.StatusOK
	if method == http.MethodPost {
		want = http.StatusAccepted
	}
	requireStewardAPIStatus(t, r, want)
	requireCurationOK(t, json.Unmarshal(r.Body.Bytes(), out))
}

func (f *descriptionFixture) descriptions(t *testing.T, method string) (q curation.DescriptionModelQueueStatus) {
	t.Helper()
	f.requestDescription(t, method, descriptionQueuePath, &q)
	return
}

func (f *descriptionFixture) single(t *testing.T, method, target string) (s curation.DescriptionModelStatus) {
	t.Helper()
	f.requestDescription(t, method, f.path(target), &s)
	return
}

func (f *descriptionFixture) pending(t *testing.T, target string) string {
	t.Helper()
	return programString(t, f.application, `SELECT id FROM curation_pending_items WHERE kind=$1
 AND (target_id=$2 OR artist_id=$3) ORDER BY created_at DESC LIMIT 1`, target+"_description", f.a, f.artist)
}

func (f *descriptionFixture) claim(t *testing.T, kind model.TaskKind, want string) curation.PendingItem {
	t.Helper()
	ctx := curation.WithArtistWebActor(t.Context(), f.admin.id)
	rows, err := f.writer.ClaimModelKind(ctx, modelConversation(t, f.curationFixture), f.clock.options().Now(), 1, []string{"artist", "release"}, string(kind), "")
	requireCurationOK(t, err)
	if len(rows) != 1 || rows[0].Kind != want {
		t.Fatalf("领取 %s 得到 %+v，期望 %s", kind, rows, want)
	}
	return rows[0]
}

func TestPostgreSQLDescriptionModelAPISamples(t *testing.T) {
	f := newDescriptionFixture(t, false)
	samples := newAPISampleRecorder(t, f.application)
	samples.scope = descriptionModelSamples
	samples.forbid(f.admin.token)
	record := func(name, method, path string, status int) {
		t.Helper()
		r := f.application.request(t, method, path, nil, &f.admin, map[string]string{"X-Request-ID": sampleRequestID})
		if status == 409 {
			requireAPIError(t, r, status, "description_not_needed")
		}
		samples.record(samples.scope+"/"+name, r, status)
	}
	artist, release := f.path("artist"), f.path("release")
	record("artist-ready", "GET", artist, 200)
	record("artist-start", "POST", artist, 202)
	record("release-start", "POST", release, 202)
	record("queue-stop", "DELETE", descriptionQueuePath, 200)
	record("queue-start", "POST", descriptionQueuePath, 202)
	p := f.claim(t, model.DescriptionModel, "release_description")
	requireCurationOK(t, f.writer.RecordItemUsage(t.Context(), f.clock.options().Now(), p.ID, p.ConversationID, 193, 7, 0, 0))
	requireCurationOK(t, f.writer.AddItemCalls(t.Context(), p.ID, p.ConversationID, 1))
	record("release-running", "GET", release, 200)
	record("artist-queued", "GET", artist, 200)
	record("queue-running", "GET", descriptionQueuePath, 200)
	mustExec(t, f.application, "UPDATE curation_description_model_queue SET run_tool_calls=399")
	requireCurationOK(t, f.writer.AddItemCalls(t.Context(), p.ID, p.ConversationID, 1))
	requireCurationOK(t, f.writer.ReleaseClaimed(t.Context(), p.ConversationID, false, nil))
	record("queue-run-limit", "GET", descriptionQueuePath, 200)
	mustExec(t, f.application, "UPDATE curation_work_states SET needs_work=true WHERE target_id=$1", f.a)
	record("not-needed", "POST", release, 409)
	samples.finish()
}

func TestPostgreSQLDescriptionModelConfiguration(t *testing.T) {
	f := newDescriptionFixture(t, false)
	paths := []string{f.path("release"), f.path("artist"), descriptionQueuePath}
	for _, path := range paths {
		for _, method := range []string{"GET", "POST", "DELETE"} {
			if method == "DELETE" && path != descriptionQueuePath {
				continue
			}
			requireAPIError(t, f.application.request(t, method, path, nil, &f.ordinary, nil), 403, "forbidden")
		}
	}
	check := func(configured bool, code string) {
		t.Helper()
		for _, path := range paths {
			var s struct {
				Configured bool
				CanStart   bool `json:"can_start"`
			}
			f.requestDescription(t, "GET", path, &s)
			if s.Configured != configured || s.CanStart != (code == "") {
				t.Errorf("%s 配置状态 %+v，期望 configured=%t，冲突码 %q", path, s, configured, code)
			}
			if code != "" {
				requireAPIError(t, f.application.request(t, "POST", path, nil, &f.admin, nil), 409, code)
			}
		}
	}
	f.stewardSettings(t, &f.admin, map[string]any{"model": ""})
	check(false, "model_not_configured")
	f.stewardSettings(t, &f.admin, map[string]any{"model": "mock-model", "search_source": "none"})
	check(false, "search_unconfigured")
	f.configureMock(t)
	f.update(t, "PUT", curationBase+"/sources/web_search", map[string]bool{"enabled": false})
	check(true, "source_disabled")
	f.update(t, "PUT", curationBase+"/sources/web_search", map[string]bool{"enabled": true})
	check(true, "")
	for _, target := range []string{"release", "artist"} {
		for _, method := range []string{"GET", "POST"} {
			path := "/api/v1/" + target + "s/"
			requireAPIError(t, f.application.request(t, method, path+"bad/description-model", nil, &f.admin, nil), 400, "invalid_id")
			requireAPIError(t, f.application.request(t, method, path+uuid.New()+"/description-model", nil, &f.admin, nil), 404, "not_found")
		}
	}
}

func TestPostgreSQLDescriptionModelStopResume(t *testing.T) {
	f := newDescriptionFixture(t, false)
	if q := f.descriptions(t, "GET"); q.State != "idle" || q.Total != 0 || q.CanStop {
		t.Fatalf("初始状态 %+v", q)
	}
	var gen int64
	for i, target := range []string{"artist", "release"} {
		for range 2 {
			s := f.single(t, "POST", target)
			if s.State != "queued" || s.CanStart || !s.CanStop || s.Queue == nil || s.Queue.Position != 1 || s.Queue.Total != i+1 {
				t.Fatalf("%s 入队 %+v", target, s)
			}
			if gen == 0 {
				gen = s.Queue.Generation
			}
			if gen == 0 || s.Queue.Generation != gen {
				t.Fatalf("单项代次 %+v，期望 %d", s.Queue, gen)
			}
		}
	}
	if s := f.single(t, "GET", "artist"); s.Queue == nil || s.Queue.Position != 2 || s.Queue.Total != 2 {
		t.Fatalf("发行应排在艺人前，艺人位置 %+v", s.Queue)
	}
	p := f.claim(t, model.DescriptionModel, "release_description")
	requireCurationOK(t, f.writer.AddItemCalls(t.Context(), p.ID, p.ConversationID, 2))
	stopped := f.descriptions(t, "DELETE")
	if stopped.State != "stopped" || stopped.StopReason == nil || *stopped.StopReason != "admin" || stopped.CanStop || !stopped.CanStart || stopped.Generation != gen {
		t.Fatalf("停止队列 %+v", stopped)
	}
	requireCurationOK(t, f.writer.ReleaseClaimed(t.Context(), p.ConversationID, false, nil))
	if s := f.single(t, "POST", "artist"); !s.CanStop || s.Queue == nil || s.Queue.Generation != gen {
		t.Fatalf("单项接续 %+v", s)
	}
	if s := f.single(t, "GET", "release"); !s.CanStart || s.CanStop {
		t.Fatalf("单项接续误启发行 %+v", s)
	}
	q := f.descriptions(t, "POST")
	if q.Generation != gen || q.State != "running" || q.StopReason != nil || q.RunToolCalls != 2 || q.Queued != 2 || q.Total != 2 {
		t.Fatalf("整轮接续 %+v", q)
	}
	if s := f.single(t, "GET", "release"); !s.CanStop || s.Usage.ToolCalls != 2 {
		t.Fatalf("接续后发行 %+v", s)
	}
}

func (f *descriptionFixture) notNeeded(t *testing.T, target string) {
	t.Helper()
	if s := f.single(t, "GET", target); s.CanStart {
		t.Errorf("%s 仍可启动 %+v", target, s)
	}
	requireAPIError(t, f.application.request(t, "POST", f.path(target), nil, &f.admin, nil), 409, "description_not_needed")
}

func TestPostgreSQLDescriptionModelCandidates(t *testing.T) {
	f := newDescriptionFixture(t, false)
	app := f.application
	for _, state := range []string{"pending", "try_later", "done"} {
		mustExec(t, app, `UPDATE curation_work_states SET status=$1,needs_work=($1='done'),
 next_attempt_at=CASE WHEN $1='try_later' THEN now()+interval '1 day' END WHERE target_id IN ($2,$3)`, state, f.a, f.artist)
		f.notNeeded(t, "release")
		f.notNeeded(t, "artist")
		if q := f.descriptions(t, "POST"); q.Total != 0 {
			t.Fatalf("工作未完成 %s 仍入队 %+v", state, q)
		}
	}
	f.done(t)
	for _, names := range [][2]string{{"未知专辑", webSearchArtistName}, {descriptionTitle, "Unknown Artist"}, {descriptionTitle, "Various Artists"}} {
		mustExec(t, app, "UPDATE releases SET title=$2,artist=$3 WHERE id=$1", f.a, names[0], names[1])
		refreshFixtureLayers(t, app, f.a)
		f.notNeeded(t, "release")
	}
	mustExec(t, app, "UPDATE releases SET title=$2,artist=$3 WHERE id=$1", f.a, descriptionTitle, webSearchArtistName)
	refreshFixtureLayers(t, app, f.a)
	track, _ := externalTrack(t, app, f.a)
	mustExec(t, app, "UPDATE tracks SET source_status='missing' WHERE id=$1", track)
	requireAPIError(t, app.request(t, "POST", f.path("release"), nil, &f.admin, nil), 404, "not_found")
	if q := f.descriptions(t, "POST"); q.Total != 0 {
		t.Fatalf("不可见发行和艺人仍入队 %+v", q)
	}
	mustExec(t, app, "UPDATE tracks SET source_status='present' WHERE id=$1", track)
	rev := readReleaseDescription(t, f.curationFixture).Revision
	requireDescriptionEdit(t, putDescription(t, app, &f.admin, f.a, uuid.New(), rev, "人工介绍"), f.a, "manual", rev+1)
	rev = readArtistMedia(t, app, &f.admin, f.artist).Revision
	requireArtistMediaEdit(t, artistMediaCommand(t, app, &f.admin, "PUT", f.artist, "/bio", uuid.New(), map[string]any{"expected_revision": rev, "text": "人工简介", "lang": "zh"}), f.artist, "", rev+1)
	f.done(t)
	f.notNeeded(t, "release")
	f.notNeeded(t, "artist")
	if q := f.descriptions(t, "POST"); q.Total != 0 {
		t.Fatalf("已有人工介绍仍入队 %+v", q)
	}
}

func TestPostgreSQLDescriptionModelArtistFamily(t *testing.T) {
	base := newArtistWebSearchFixture(t, "", false, false, nil)
	base.configureMock(t)
	f := &descriptionFixture{artistWebSearchFixture: base}
	app := f.application
	f.addNamedRelease(t, webSearchArtistName)
	track := f.addRelease(t, "并入纸屿")
	mustExec(t, app, `INSERT INTO track_credits(track_id,role,name,position) VALUES($1,'composer','只作曲的合作者',1)`, track)
	f.addRelease(t, "已关联维基数据")
	publishSearch(t, app)
	f.artist = f.artistID(t, webSearchArtistName)
	alias, composer, wd := f.artistID(t, "并入纸屿"), f.artistID(t, "只作曲的合作者"), f.artistID(t, "已关联维基数据")
	merge := &artistMergeFixture{programFixture: &programFixture{curationFixture: f.curationFixture}}
	merge.manualMerge(t, f.artist, alias)
	linkArtistMedia(t, app, f.artist, artistMediaMBID)
	mustExec(t, app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
 VALUES(gen_random_uuid(),'wikidata','artist',$1,'Q900005','artist_credit','certain')`, wd)
	mustExec(t, app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status,needs_work)
 SELECT 'artist_media',id,1,'合成艺人','done',false FROM artists WHERE id IN ($1,$2,$3,$4)
 ON CONFLICT(subject,target_id) DO UPDATE SET status='done',needs_work=false`, alias, composer, wd, f.artist)
	if q := f.descriptions(t, "POST"); q.Total != 2 || q.Queued != 2 {
		t.Fatalf("应仅选两位已有身份的规范主艺人 %+v", q)
	}
	b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_pending_items WHERE kind='artist_description' AND artist_id IN ($1,$2)
 AND jsonb_array_length(evidence->'known_links')=1`, wd, f.artist)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE artist_id=$1 AND evidence->'albums' ? '沿岸合成专辑'`, f.artist)
	for _, id := range []string{alias, composer} {
		requireAPIError(t, app.request(t, "POST", "/api/v1/artists/"+id+"/description-model", nil, &f.admin, nil), 409, "description_not_needed")
	}
}

func TestPostgreSQLDescriptionModelGeneration(t *testing.T) {
	f := newDescriptionFixture(t, false)
	app, ctx := f.application, t.Context()
	identity := f.queue(t, "POST")
	q := f.descriptions(t, "POST")
	if q.Generation <= identity.Generation || identity.Generation <= 0 {
		t.Fatalf("未共用递增序列 认人=%+v 介绍=%+v", identity, q)
	}
	// 手动设置相同代次，单独检查两类队列的隔离。
	gen := identity.Generation
	mustExec(t, app, `UPDATE curation_description_model_queue SET generation=$1`, gen)
	mustExec(t, app, `UPDATE curation_pending_items SET artist_web_generation=$1 WHERE kind IN ('artist_description','release_description')`, gen)
	if s := f.status(t, f.artist, "queued", 0); s.Queue == nil || s.Queue.Total != 1 || s.Queue.Position != 1 {
		t.Fatalf("认人位置 %+v", s.Queue)
	}
	if s := f.single(t, "GET", "artist"); s.Queue == nil || s.Queue.Total != 2 || s.Queue.Position != 2 {
		t.Fatalf("介绍位置 %+v", s.Queue)
	}
	f.descriptions(t, "DELETE")
	p := f.claim(t, model.ArtistWeb, "artist_identity")
	requireCurationOK(t, f.writer.AddItemCalls(ctx, p.ID, p.ConversationID, 3))
	requireCurationOK(t, f.writer.RecordItemUsage(ctx, f.clock.options().Now(), p.ID, p.ConversationID, 90, 10, 0, 0))
	if q = f.descriptions(t, "GET"); q.Total != 2 || q.Queued != 2 || q.Running != 0 || q.RunToolCalls != 0 || q.RunTokens != 0 {
		t.Fatalf("认人影响介绍 %+v", q)
	}
	f.descriptions(t, "POST")
	f.queue(t, "DELETE")
	d := f.claim(t, model.DescriptionModel, "release_description")
	requireCurationOK(t, f.writer.AddItemCalls(ctx, d.ID, d.ConversationID, 2))
	requireCurationOK(t, f.writer.RecordItemUsage(ctx, f.clock.options().Now(), d.ID, d.ConversationID, 40, 10, 0, 0))
	if q = f.descriptions(t, "GET"); q.State != "running" || q.Running != 1 || q.Queued != 1 || q.RunToolCalls != 2 || q.RunTokens != 50 {
		t.Fatalf("介绍额度或计数 %+v", q)
	}
	requireCurationOK(t, curation.ResolvePendingItem(ctx, app.database, d.ID, d.ConversationID, "applied"))
	if s := f.status(t, f.artist, "running", 0); s.Usage.ToolCalls != 3 || s.Usage.Tokens != 100 {
		t.Fatalf("介绍影响认人 %+v", s)
	}
	if got := f.queue(t, "GET"); got.State != "stopped" || got.Total != 1 || got.Running != 1 || got.Processed != 0 {
		t.Fatalf("认人计数 %+v", got)
	}
	d = f.claim(t, model.DescriptionModel, "artist_description")
	requireCurationOK(t, curation.ResolvePendingItems(ctx, app.database, f.artist, "artist_identity", "applied"))
	if f.item(t, d.ID).Status != "in_progress" || f.queue(t, "GET").Processed != 1 {
		t.Fatal("认人结清误伤艺人介绍")
	}
	requireCurationOK(t, curation.ResolvePendingItem(ctx, app.database, d.ID, d.ConversationID, "applied"))
	requireCurationOK(t, f.writer.FinishDescriptionModel(ctx, gen))
	if q = f.descriptions(t, "GET"); q.State != "idle" || q.Processed != 2 || q.StopReason == nil || *q.StopReason != "done" {
		t.Fatalf("介绍结清 %+v", q)
	}
}

const descriptionText = "纸屿在专辑《潮线以北》中用木吉他和潮汐的声音记录沿岸生活。"

func descriptionPages(w http.ResponseWriter, r *http.Request) bool {
	var body string
	switch r.URL.Path {
	case "/description/title":
		body = "这里仅介绍专辑《潮线以北》。"
	case "/description/both":
		body = descriptionText
	default:
		return false
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, "<html><body><p>"+body+"</p></body></html>")
	return true
}

func submitDescription(t *testing.T, q schedulerRequest, id string, urls ...string) []catalog.Citation {
	t.Helper()
	var refs []catalog.Citation
	for _, url := range urls {
		refs = append(refs, catalog.Citation{URL: url, Title: "合成名录"})
	}
	q.tool(t, "submit_description", map[string]any{"item_id": id, "text": descriptionText, "lang": "zh", "citations": refs})
	return refs
}

func (f *descriptionFixture) retry(t *testing.T, id, code string) schedulerRequest {
	t.Helper()
	q := f.next(t, false)
	p := f.item(t, id)
	got := programString(t, f.application, `SELECT coalesce(c.error_code,'') FROM steward_tool_calls c JOIN steward_messages m ON m.id=c.message_id
 WHERE m.conversation_id=$1 ORDER BY m.sequence DESC,c.position DESC LIMIT 1`, p.ConversationID)
	if p.Status != "in_progress" || got != code {
		t.Fatalf("核对失败应保留本项并返回 %s，状态 %s，工具记录 %s", code, p.Status, f.modelToolResults(t))
	}
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations o JOIN curation_pending_items p ON o.target_id=coalesce(p.target_id,p.artist_id) WHERE p.id=$1 AND o.operation_type IN ('artist_external_bio','release_external_description')`, id)
	return q
}

func (f *descriptionFixture) applied(t *testing.T, target, id string, refs []catalog.Citation) string {
	t.Helper()
	schedulerWait(t, "介绍写入并结清", func() bool {
		p := f.item(t, id)
		if p.Status == "shelved" {
			t.Fatalf("提交被搁置，工具记录 %s", f.modelToolResults(t))
		}
		return p.Status == "resolved"
	})
	table, field, kind, object := "release_external_descriptions", "description", "release_external_description", f.a
	detail := func() *catalog.ArtistBio { return readReleaseDescription(t, f.curationFixture).Description }
	if target == "artist" {
		table, field, kind, object = "artist_external_bios", "bio", "artist_external_bio", f.artist
		detail = func() *catalog.ArtistBio { return readArtistMedia(t, f.application, &f.admin, f.artist).Bio }
	} else {
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_external_descriptions WHERE release_id=$1 AND external_id='release'`, f.a)
	}
	got := detail()
	if got == nil || got.Source != "web_search" || catalog.MediaRank(got.Source) != 1 || got.SourceURL == nil || *got.SourceURL != refs[0].URL || got.Lang != "zh" || got.Text != descriptionText || !slices.Equal(got.Citations, refs) {
		t.Fatalf("介绍来源或引用错误 %+v", got)
	}
	// PostgreSQL 的 xmin 标识写入行版本的事务，用它核对资料、操作和结清同一次提交。
	return programString(t, f.application, `SELECT o.id FROM `+table+` m JOIN operations o ON o.id=m.operation_id
 JOIN curation_pending_items p ON p.id=$1 WHERE p.status='resolved' AND p.resolution='applied'
 AND p.xmin=m.xmin AND o.xmin=m.xmin AND o.target_id=$2 AND o.operation_type=$3 AND o.actor_id=$4
 AND o.after_state->$5::text->>'external_id'=$6 AND o.after_state->>'model'='test-main'
 AND m.source='web_search' AND `+catalog.MediaRankSQL+`=1`, id, object, kind, f.admin.id, field, target)
}

func (f *descriptionFixture) finished(t *testing.T, total int) {
	t.Helper()
	schedulerWait(t, "队列自然结束", func() bool { return f.descriptions(t, "GET").State == "idle" })
	q := f.descriptions(t, "GET")
	if q.StopReason == nil || *q.StopReason != "done" || q.Processed != total || q.Total != total || q.CanStop {
		t.Fatalf("自然结束 %+v", q)
	}
}

func TestPostgreSQLDescriptionModelCitationsAndUndo(t *testing.T) {
	f := newDescriptionFixture(t, true)
	both, title, coast := f.endpoint+"/description/both", f.endpoint+"/description/title", f.endpoint+"/searxng/artists/coast"
	f.single(t, "POST", "release")
	release := f.pending(t, "release")
	q := f.next(t, false)
	requireDescriptionItem(t, q, release)
	var names []string
	for _, tool := range q.Tools {
		names = append(names, tool.Function.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"fetch_page", "shelve_pending_item", "submit_description", "web_search"}) {
		t.Fatalf("模型工具 %v", names)
	}
	q.tool(t, "web_search", map[string]string{"q": webSearchArtistName})
	f.next(t, false).tool(t, "fetch_page", map[string]string{"url": title})
	submitDescription(t, f.next(t, false), release, title, coast)
	q = f.retry(t, release, "no_evidence")
	q.tool(t, "fetch_page", map[string]string{"url": both})
	submitDescription(t, f.next(t, false), release, both, f.endpoint+"/description/unknown")
	q = f.retry(t, release, "invalid_citation")
	refs := submitDescription(t, q, release, both, coast)
	opRelease := f.applied(t, "release", release, refs)
	f.finished(t, 1)
	f.single(t, "POST", "artist")
	artist := f.pending(t, "artist")
	// 上一项的成功读取不能为下一项作证。
	submitDescription(t, f.next(t, false), artist, both)
	q = f.retry(t, artist, "invalid_citation")
	q.tool(t, "fetch_page", map[string]string{"url": "http://127.0.0.1/private"})
	q = f.retry(t, artist, "fetch_blocked_address")
	q.tool(t, "fetch_page", map[string]string{"url": title})
	submitDescription(t, f.next(t, false), artist, title)
	q = f.retry(t, artist, "no_evidence")
	q.tool(t, "web_search", map[string]string{"q": webSearchArtistName})
	refs = submitDescription(t, f.next(t, false), artist, coast)
	opArtist := f.applied(t, "artist", artist, refs)
	f.finished(t, 1)
	for _, row := range []struct{ target, id, subject, op string }{
		{"artist", f.artist, "artist_bio", opArtist}, {"release", f.a, "album_description", opRelease},
	} {
		undo := f.undo(t, row.op)["operation_id"].(string)
		curationCRequireMarker(t, f.curationFixture, row.target, row.id, row.subject, "web_search\x00"+row.target, undo, map[string]any{"source": "web_search", "external_id": row.target})
	}
	if readArtistMedia(t, f.application, &f.admin, f.artist).Bio != nil || readReleaseDescription(t, f.curationFixture).Description != nil {
		t.Fatal("撤销后仍显示模型介绍")
	}
	f.done(t)
	f.notNeeded(t, "artist")
	f.notNeeded(t, "release")
	if q := f.descriptions(t, "POST"); q.State != "idle" || q.Queued != 0 {
		t.Fatalf("撤销后重新入队 %+v", q)
	}
}

func TestPostgreSQLDescriptionModelReplacement(t *testing.T) {
	f := newDescriptionFixture(t, true)
	f.curationFixture.enable(t)
	linkDescriptionGroup(t, f.curationFixture, descriptionMBID)
	linkArtistMedia(t, f.application, f.artist, artistMediaMBID)
	f.done(t)
	url := f.endpoint + "/description/both"
	f.descriptions(t, "POST")
	for _, target := range []string{"release", "artist"} {
		id := f.pending(t, target)
		q := f.next(t, false)
		requireDescriptionItem(t, q, id)
		q.tool(t, "fetch_page", map[string]string{"url": url})
		refs := submitDescription(t, f.next(t, false), id, url)
		f.applied(t, target, id, refs)
	}
	f.finished(t, 2)
	applyWikiDescription(t, f.curationFixture)
	_, err := f.writer.ApplyArtistBio(t.Context(), curation.ArtistBioRequest{ArtistID: f.artist, MBID: artistMediaMBID, Key: uuid.New(), Bio: sources.ArtistBio{ID: "artist-page", Lang: "zh", Text: "开放来源的艺人简介。", Attribution: sources.Attribution{Source: "theaudiodb", SourceURL: "https://www.theaudiodb.com/artist/12"}}})
	requireCurationOK(t, err)
	if d := readReleaseDescription(t, f.curationFixture).Description; d == nil || d.Source != "wikipedia" || d.Text != wikiDescriptionRequest(f.a).Description.Text {
		t.Fatalf("开放来源未替换发行介绍 %+v", d)
	}
	if d := readArtistMedia(t, f.application, &f.admin, f.artist).Bio; d == nil || d.Source != "theaudiodb" || d.Text != "开放来源的艺人简介。" {
		t.Fatalf("开放来源未替换艺人介绍 %+v", d)
	}
	f.done(t)
	f.notNeeded(t, "artist")
	f.notNeeded(t, "release")
}

func TestPostgreSQLDescriptionModelItemLimits(t *testing.T) {
	for _, tc := range []struct {
		name         string
		calls, input int
		tokens       int64
	}{
		{"calls", 8, 13, 160}, {"tokens", 1, 39993, 40000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDescriptionFixture(t, true)
			f.single(t, "POST", "artist")
			id := f.pending(t, "artist")
			for range tc.calls {
				q := f.next(t, false)
				q.inputTokens = tc.input
				q.tool(t, "web_search", map[string]string{"q": webSearchArtistName})
			}
			f.finished(t, 1)
			s := f.single(t, "GET", "artist")
			if s.State != "shelved" || s.CanStart || s.Usage.ToolCalls != tc.calls || s.Usage.Tokens != tc.tokens || s.Usage.ToolCallLimit != 8 || s.Usage.TokenLimit != 40000 {
				t.Fatalf("单项额度 %+v", s)
			}
			q := f.descriptions(t, "GET")
			if q.RunTokens != tc.tokens || q.RunToolCalls != tc.calls {
				t.Fatalf("整轮计数 %+v", q)
			}
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='shelved' AND shelved_reason='item_limit'`, id)
			f.noModelRequest(t)
		})
	}
}

func TestPostgreSQLDescriptionModelRunLimits(t *testing.T) {
	for _, tc := range []struct {
		name        string
		priorCalls  int
		priorTokens int64
		calls       int
		tokens      int64
	}{
		{"calls", 398, 0, 400, 40}, {"tokens", 0, 1979980, 1, 2000000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDescriptionFixture(t, true)
			start := f.descriptions(t, "POST")
			id := f.pending(t, "release")
			first := f.next(t, false)
			requireDescriptionItem(t, first, id)
			// 预置同轮其他项的开销，下一步在请求前重新读取整轮余量。
			mustExec(t, f.application, `UPDATE curation_description_model_queue SET run_tool_calls=$1,run_tokens=$2`, tc.priorCalls, tc.priorTokens)
			first.tool(t, "web_search", map[string]string{"q": webSearchArtistName})
			second := f.next(t, false)
			if tc.name == "tokens" {
				if want := 20000 - modelWireInput(second.wire); want <= 0 || int64(second.outputLimit()) != want {
					t.Fatalf("整轮剩余 20000，输出上限 %d，期望 %d", second.outputLimit(), want)
				}
				second.inputTokens = 19993
			}
			second.tool(t, "web_search", map[string]string{"q": descriptionTitle})
			schedulerWait(t, "整轮停下并释放未提交项", func() bool {
				q := f.descriptions(t, "GET")
				return q.State == "stopped" && q.Running == 0
			})
			q := f.descriptions(t, "GET")
			if q.StopReason == nil || *q.StopReason != "run_limit" || q.RunToolCalls != tc.calls || q.RunTokens != tc.tokens || q.RunToolCallLimit != 400 || q.RunTokenLimit != 2000000 || q.Queued != 2 || q.CanStop || !q.CanStart {
				t.Fatalf("整轮限额 %+v", q)
			}
			f.noModelRequest(t)
			resumed := f.descriptions(t, "POST")
			if resumed.Generation <= start.Generation || resumed.State != "running" || resumed.StopReason != nil || resumed.RunToolCalls != 0 || resumed.RunTokens != 0 {
				t.Fatalf("重启未开始新一轮 %+v", resumed)
			}
			request := f.next(t, false)
			requireDescriptionItem(t, request, id)
			if s := f.single(t, "GET", "release"); s.Usage.ToolCalls != tc.calls-tc.priorCalls || s.Usage.Tokens != tc.tokens-tc.priorTokens {
				t.Fatalf("跨轮单项用量 %+v", s.Usage)
			}
			f.descriptions(t, "DELETE")
			request.complete(t)
		})
	}
}

func TestPostgreSQLDescriptionModelLastCall(t *testing.T) {
	f := newDescriptionFixture(t, true)
	f.single(t, "POST", "release")
	id := f.pending(t, "release")
	url := f.endpoint + "/description/both"
	for i := range 7 {
		q := f.next(t, false)
		if i == 0 {
			mustExec(t, f.application, "UPDATE curation_description_model_queue SET run_tool_calls=392")
		}
		q.tool(t, "fetch_page", map[string]string{"url": url})
	}
	refs := submitDescription(t, f.next(t, false), id, url)
	f.applied(t, "release", id, refs)
	q := f.descriptions(t, "GET")
	if q.State != "stopped" || q.StopReason == nil || *q.StopReason != "run_limit" || q.RunToolCalls != 400 || q.Processed != 1 {
		t.Fatalf("最后一次提交后队列 %+v", q)
	}
	if s := f.single(t, "GET", "release"); s.State != "none" || s.Usage.ToolCalls != 8 {
		t.Fatalf("最后一次提交被搁置 %+v", s)
	}
}

func TestPostgreSQLDescriptionModelDailyAndEstimatedUsage(t *testing.T) {
	f := newDescriptionFixture(t, true)
	now := f.clock.options().Now()
	f.update(t, "PUT", curationBase+"/settings", map[string]int{"daily_token_limit": 20000})
	requireCurationOK(t, f.writer.AddModelUsage(t.Context(), now, 19000, 1000, 0, 0))
	f.single(t, "POST", "artist")
	if q := f.descriptions(t, "GET"); q.RetryAt == nil || !q.RetryAt.Equal(curation.NextBudgetDay(now)) || q.Queued != 1 {
		t.Fatalf("共享日账达到上限 %+v", q)
	}
	f.noModelRequest(t)
	f.clock.now.Add(int64(24 * time.Hour))
	first := f.next(t, false)
	if want := 20000 - modelWireInput(first.wire); want <= 0 || int64(first.outputLimit()) != want {
		t.Fatalf("日账恢复后的输出上限 %d，期望 %d", first.outputLimit(), want)
	}
	f.update(t, "PUT", curationBase+"/settings", map[string]int{"daily_token_limit": 100000})
	first.inputTokens = 18993
	first.tool(t, "web_search", map[string]string{"q": webSearchArtistName})
	next := f.next(t, false)
	if want := 21000 - modelWireInput(next.wire); want <= 0 || int64(next.outputLimit()) != want {
		t.Fatalf("本项剩余 21000，输出上限 %d，期望 %d", next.outputLimit(), want)
	}
	next.fail <- schedulerHTTPFailure{status: http.StatusServiceUnavailable, retryAfter: "0"}
	f.finished(t, 1)
	s, q, today := f.single(t, "GET", "artist"), f.descriptions(t, "GET"), f.progress(t).Today
	if s.State != "shelved" || s.Usage.Tokens != 40000 || q.RunTokens != 40000 || today.InputTokens != 18993 || today.OutputTokens != 7 {
		t.Fatalf("缺报估算 单项=%+v 整轮=%+v 日账=%+v", s, q, today)
	}
}

func requireDescriptionItem(t *testing.T, q schedulerRequest, id string) {
	t.Helper()
	prompt := curationRulePrompt(t, q)
	if !strings.Contains(prompt, id) || !strings.Contains(prompt, webSearchArtistName) || !strings.Contains(prompt, descriptionTitle) {
		t.Fatalf("介绍请求缺少本项 %s、艺人或专辑信息 %s", id, prompt)
	}
}
