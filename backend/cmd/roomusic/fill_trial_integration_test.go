package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/app"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const fillTestReleaseMBID = "30000000-0000-4000-8000-000000000001"
const fillTestMusicBrainzPath = "/musicbrainz/ws/2/release/" + fillTestReleaseMBID

type trialTestDB struct {
	db               *sql.DB
	actor, root, run string
	data             string
	probes           atomic.Int32
}

type trialTestAlbum struct {
	id, title, artist, status string
	tracks                    []trialTestTrack
	log, edition              bool
}

type trialTestTrack struct {
	title, file string
	disc, pos   int
	seconds     int
	tags        string
}

const trialNoisyTags = `{
	"track_total":2,"release_date":{"year":2021},"comments":[{"key":"COMMENT","value":"合成试填备注"}],
	"track_gain":-3,"album_gain":-4,"track_peak":0.7,"album_peak":0.9,
	"legacy_artist_parts":{"artist":[{"tag_key":"ARTIST","raw":"gYI="}]}
}`

func TestPostgreSQLFillTrialReadOnlyAndSampling(t *testing.T) {
	f := newTrialTestDB(t)
	tide := trialTestAlbum{id: trialTestID(20), title: "潮线以北", artist: "纸屿", status: "unmatched", tracks: []trialTestTrack{
		{"潮汐信箱", "试填/潮线以北/碟一/01 潮汐信箱.flac", 1, 1, 180, trialNoisyTags},
		{"细雨码头", "试填/潮线以北/碟二/02 细雨码头.flac", 1, 2, 192, "{}"},
	}}
	f.seed(t, tide)
	for _, tc := range []struct {
		n      int
		name   string
		status string
		shape  string
	}{
		{1, "网页单曲", "matched", "single"},
		{2, "部分收录", "matched", "partial"},
		{3, "苹果介质", "matched", "m4a"},
		{4, "双碟发行", "matched", "multidisc"},
		{5, "抓轨日志", "matched", "rip"},
		{6, "群星合辑", "matched", "compilation"},
		{7, "地区版本", "matched", "edition"},
		{8, "另一网页单曲", "matched", "single"},
		{9, "超额网页单曲", "matched", "single"},
		{10, "候补待识别", "", ""},
		{21, "冲突发行", "conflict", ""},
	} {
		f.seed(t, trialAlbumWithShape(tc.n, tc.name, tc.status, tc.shape))
	}

	testsupport.RefreshFieldLayers(t, f.db)
	stub := f.model(t, trialModelStep{probe: true}, trialModelStep{})
	f.exec(t, `INSERT INTO curation_model_usage(day,input_tokens,output_tokens) VALUES (CURRENT_DATE,123,45)`)
	// 夹具更新模型设置会排队刷新关注项，等待后台提交后再取基线。
	f.waitForAttentionRefresh(t)
	before := fillTrialTableState(t, f.db)
	report, summary := f.runCommand(t, "probe.json", 10, 10, true, 0)
	if !reflect.DeepEqual(report.Summary, summary) {
		t.Fatalf("标准输出和报告汇总不一致 %+v %+v", summary, report.Summary)
	}
	checkFillTrialSamples(t, report, []int{20, 21, 1, 2, 3, 4, 5, 6, 7, 8},
		[]string{"", "", "single", "partial", "m4a", "multidisc", "rip", "compilation", "edition", "single"})
	batch := stub.calls()
	if len(batch) != 1 || len(batch[0].items) != 10 {
		t.Fatalf("期望单次零工具模型调用和十项目录 %+v", batch)
	}
	item, sent := report.Albums[0].Input, batch[0].items[0]
	if item.Digest == "" || sent.Digest != item.Digest || sent.Item != "i1" || item.ShortID != "i1" ||
		item.IDMap["r1"] != tide.id || item.IDMap["d1"] != path.Dir(tide.tracks[0].file) ||
		item.IDMap["d2"] != path.Dir(tide.tracks[1].file) {
		t.Fatalf("真实输入与模型短号不匹配 %+v %+v", item, sent)
	}
	if len(sent.Directories) != 2 || len(report.Albums[0].Checks) != 1 {
		t.Fatalf("应收到两个目录和一个专辑名核对项 %+v %+v", sent, report.Albums[0].Checks)
	}
	for i, directory := range sent.Directories {
		if path.IsAbs(directory.Path) || directory.Path != path.Dir(tide.tracks[i].file) || item.IDMap[directory.ID] != directory.Path {
			t.Errorf("第 %d 个目录短号及相对路径 %+v", i, directory)
		}
	}
	check := report.Albums[0].Checks[0]
	if !check.Accepted || check.Field != "album" || check.Target != tide.id || check.Value != tide.title || check.Source.Directory != sent.Directories[1].Path {
		t.Errorf("目录出处与发行专辑名核对 %+v", check)
	}
	modelFile, reportFile := sent.Releases[0].Files[0], item.Releases[0].Files[0]
	assertFillTrialTags(t, modelFile.ScanTags, false)
	assertFillTrialTags(t, reportFile.ScanTags, true)
	if !slices.Equal(modelFile.Tags["COMMENT"], []string{"合成试填备注"}) {
		t.Errorf("模型输入缺少文件独有的备注原文：%+v", modelFile.Tags)
	}
	var fingerprints []string
	for _, release := range item.Releases {
		for _, file := range release.Files {
			fingerprints = append(fingerprints, operations.Fingerprint([]any{file.ID, file.Path, file.Cue, file.Tags, file.CueTags}))
		}
	}
	slices.Sort(fingerprints)
	if item.Digest != operations.Fingerprint(fingerprints) {
		t.Error("领取摘要应由真实文件编号、路径和可引用原文生成")
	}
	if summary.Probe == nil || summary.Probe.Total != 1 || summary.Probe.Passed != 1 || summary.Found != 1 ||
		summary.Memory != 1 || summary.InputTokens != 13 || summary.OutputTokens != 7 || f.probes.Load() != 1 {
		t.Fatalf("探测或用量汇总错误 %+v，上游请求 %d，线索 %+v", summary, f.probes.Load(), report.Albums[0].Hints)
	}
	if _, err := os.Stat(filepath.Join(f.data, "sources", "cache", "musicbrainz")); !os.IsNotExist(err) {
		t.Errorf("试填产生了 MusicBrainz 缓存目录，stat 错误 %v", err)
	}

	small, _ := f.runCommand(t, "priority.json", 2, 2, false, 0)
	checkFillTrialSamples(t, small, []int{20, 21}, []string{"", ""})
	if calls := stub.calls(); len(calls) != 2 || len(calls[1].items) != 2 {
		t.Fatalf("紧限额应只发送两条问题样本 %+v", calls)
	}
	after := fillTrialTableState(t, f.db)
	for table, old := range before {
		if after[table] != old {
			t.Errorf("试填前后表 %s 的行数或行版本/内容变化 %+v → %+v", table, old, after[table])
		}
	}
	if len(before) != len(after) {
		t.Errorf("试填前后表数变化 %d → %d", len(before), len(after))
	}
	t.Logf("比较试填前后全部 %d 张表的行数、行版本和内容，含预置用量的 curation_model_usage", len(before))
}

func (f *trialTestDB) waitForAttentionRefresh(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		var requested, processed int64
		var cursorPending bool
		err := f.db.QueryRowContext(ctx, `SELECT r.generation,p.generation,p.cursor_id IS NOT NULL
			FROM catalog_attention_refresh_requests r JOIN catalog_attention_refresh_progress p USING(id)`).
			Scan(&requested, &processed, &cursorPending)
		if err != nil {
			t.Fatalf("读取关注项刷新进度失败：%v", err)
		}
		if requested == processed && !cursorPending {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("关注项刷新未空闲，请求代次 %d，已处理代次 %d，仍有游标 %t：%v", requested, processed, cursorPending, ctx.Err())
		}
	}
}

func newTrialTestDB(t *testing.T) *trialTestDB {
	t.Helper()
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "fill_trial_"))
	requireFillTrial(t, err)
	t.Cleanup(func() { requireFillTrial(t, db.Close()) })

	temp := filepath.Join("..", "..", "..", "temp")
	requireFillTrial(t, os.MkdirAll(temp, 0700))
	data, err := os.MkdirTemp(temp, "fill-trial-")
	requireFillTrial(t, err)
	t.Cleanup(func() { requireFillTrial(t, os.RemoveAll(data)) })
	t.Setenv("ROOMUSIC_DATA_DIR", data)
	root := t.TempDir()
	f := &trialTestDB{db: db, actor: uuid.New(), root: uuid.New(), run: uuid.New(), data: data}
	mock, err := upstreammock.New(upstreammock.Options{})
	requireFillTrial(t, err)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == fillTestMusicBrainzPath {
			f.probes.Add(1)
		}
		mock.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)

	requireFillTrial(t, app.InitializeCatalog(t.Context(), db))
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	application, err := app.Open(ctx, config.Server{DataDirectory: data, UpstreamMockURL: upstream.URL}, db, frontendSub(), nil,
		app.WithCurationProgram(false, program.Options{}), app.WithCurationModel(false, model.Options{}))
	requireFillTrial(t, err)
	t.Cleanup(func() {
		cancel()
		wait, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		for _, fn := range []func(context.Context) error{application.WaitForScanScheduler, application.WaitForScans, application.WaitForCurationProgram, application.WaitForCatalogMaintenance, application.WaitForZones} {
			requireFillTrial(t, fn(wait))
		}
	})
	wait, stop := context.WithTimeout(t.Context(), 15*time.Second)
	defer stop()
	requireFillTrial(t, application.WaitForCatalogMaintenance(wait))
	requireFillTrial(t, serveFillTrial(ctx, data, application))
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,'fill-trial-admin','test-only','admin')`, f.actor)
	f.exec(t, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,$2,'active',1)`, f.root, root)
	f.exec(t, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, f.run)
	f.exec(t, `UPDATE curation_settings SET enabled_by=$1,model='fill-trial-model',max_request_tokens=60000 WHERE id=1`, f.actor)
	return f
}

func trialTestID(n int) string {
	return fmt.Sprintf("e0000000-0000-4000-8000-%012d", n)
}

func trialAlbumWithShape(n int, name, status, shape string) trialTestAlbum {
	directory := fmt.Sprintf("试填-%02d/%s", n, name)
	a := trialTestAlbum{id: trialTestID(n), title: name, artist: "合成乐团", status: status, tracks: []trialTestTrack{
		{"合成甲", directory + "/01 合成甲.flac", 1, 1, 180, "{}"},
		{"合成乙", directory + "/02 合成乙.flac", 1, 2, 192, "{}"},
	}}
	switch shape {
	case "single":
		a.tracks = a.tracks[:1]
	case "partial":
		a.tracks[0].tags = `{"track_total":4}`
	case "m4a":
		a.tracks[0].file = directory + "/01 合成甲.m4a"
	case "multidisc":
		a.tracks[1].disc, a.tracks[1].pos = 2, 1
	case "rip":
		a.log = true
	case "compilation":
		a.artist = "群星"
	case "edition":
		a.edition = true
	}
	return a
}

func (f *trialTestDB) seed(t *testing.T, a trialTestAlbum) {
	t.Helper()
	group := uuid.New()
	directory := path.Dir(a.tracks[0].file)
	version := []string{}
	if a.edition {
		version = append(version, "日本盤")
	}
	f.exec(t, `INSERT INTO release_groups(id) VALUES ($1)`, group)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind,scan_version_terms)
		VALUES ($1,$2,$3,$4,$5,$6,$6,'ordinary_directory',$7)`, a.id, group, a.title, a.artist, f.root, directory, version)
	if a.status != "" {
		f.exec(t, `INSERT INTO curation_release_match_results(release_id,source,status) VALUES ($1,'musicbrainz',$2)`, a.id, a.status)
	}
	if a.log {
		f.exec(t, `INSERT INTO release_grouping_evidence(release_id,candidate_kind,rule_id,source_refs)
			VALUES ($1,'ordinary_directory','fixture',jsonb_build_array($2::text))`, a.id, directory+"/合成抓轨.log")
	}
	mediaIDs := map[int]string{}
	for _, tr := range a.tracks {
		medium := mediaIDs[tr.disc]
		if medium == "" {
			medium = uuid.New()
			mediaIDs[tr.disc] = medium
			f.exec(t, `INSERT INTO media(id,release_id,position) VALUES ($1,$2,$3)`, medium, a.id, tr.disc)
		}
		id := uuid.New()
		f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,duration_seconds,source_root_id,relative_path,source_status,observed_at,source_kind,source_identity,scan_tags)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'present',now(),'physical',$9,$10::jsonb)`,
			id, medium, tr.pos, tr.title, a.artist, tr.disc, tr.seconds, f.root, tr.file, tr.tags)
		f.exec(t, `INSERT INTO track_observations(track_id,scan_run_id,source_kind,field_name,value)
			VALUES ($1,$2,'file_tag','album',$3),($1,$2,'file_tag','title',$4),($1,$2,'file_tag','artist',$5)`, id, f.run, a.title, tr.title, a.artist)
	}
}

func (f *trialTestDB) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	_, err := f.db.ExecContext(t.Context(), query, args...)
	requireFillTrial(t, err)
}

func requireFillTrial(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type trialTableState struct {
	count int64
	hash  string
}

func fillTrialTableState(t *testing.T, db *sql.DB) map[string]trialTableState {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	requireFillTrial(t, err)
	defer tx.Rollback()
	rows, err := tx.QueryContext(t.Context(), `SELECT format('%I.%I',schemaname,tablename) FROM pg_tables WHERE schemaname=current_schema()`)
	requireFillTrial(t, err)
	defer rows.Close()
	var tables []string
	for rows.Next() {
		var table string
		requireFillTrial(t, rows.Scan(&table))
		tables = append(tables, table)
	}
	requireFillTrial(t, rows.Err())
	requireFillTrial(t, rows.Close())
	result := make(map[string]trialTableState, len(tables))
	for _, table := range tables {
		var state trialTableState
		err = tx.QueryRowContext(t.Context(), `SELECT count(*), md5(coalesce(string_agg(row, E'\n' ORDER BY row),'')) FROM
			(SELECT to_jsonb(t)::text || ':' || t.xmin::text AS row FROM `+table+` AS t) s`).Scan(&state.count, &state.hash)
		requireFillTrial(t, err)
		result[table] = state
	}
	if len(result) == 0 || !slices.ContainsFunc(tables, func(table string) bool {
		return strings.HasSuffix(table, ".curation_model_usage") && result[table].count == 1
	}) {
		t.Fatal("快照应包含全部业务表和预置的当日用量")
	}
	requireFillTrial(t, tx.Commit())
	return result
}

func assertFillTrialTags(t *testing.T, raw json.RawMessage, wantComments bool) {
	t.Helper()
	var tags map[string]json.RawMessage
	requireFillTrial(t, json.Unmarshal(raw, &tags))
	for _, excluded := range []string{"track_gain", "album_gain", "track_peak", "album_peak", "legacy_artist_parts"} {
		if _, ok := tags[excluded]; ok {
			t.Errorf("试填扫描标签仍含 %s", excluded)
		}
	}
	if string(tags["track_total"]) != "2" || !bytes.Contains(tags["release_date"], []byte("2021")) {
		t.Errorf("去噪丢失试填所需标签 %s", raw)
	}
	if wantComments && !bytes.Contains(tags["comments"], []byte("合成试填备注")) {
		t.Errorf("试填报告缺少备注原文：%s", raw)
	}
	if !wantComments && tags["comments"] != nil {
		t.Errorf("模型输入的 scan_tags 重复发送备注：%s", raw)
	}
}

func checkFillTrialSamples(t *testing.T, report trialTestReport, ids []int, shapes []string) {
	t.Helper()
	if len(report.Albums) != len(ids) {
		t.Fatalf("抽取 %d 个目录，期望 %d", len(report.Albums), len(ids))
	}
	for i, row := range report.Albums {
		if len(row.Sample) != 1 || row.Sample[0].Release != trialTestID(ids[i]) {
			t.Errorf("第 %d 个选样 %+v，期望发行 %s", i, row.Sample, trialTestID(ids[i]))
			continue
		}
		sample := row.Sample[0]
		status := "matched"
		switch ids[i] {
		case 20:
			status = "unmatched"
		case 21:
			status = "conflict"
		}
		if sample.Status != status || shapes[i] != "" && !slices.Contains(sample.Shapes, shapes[i]) {
			t.Errorf("第 %d 个选样 %+v，期望状态 %s、形态 %s", i, sample, status, shapes[i])
		}
	}
}

type trialTestFile struct {
	ID          string              `json:"file_id"`
	Path        string              `json:"path"`
	Cue         string              `json:"cue"`
	CueTags     []string            `json:"cue_tags"`
	Tags        map[string][]string `json:"tags"`
	ScanTags    json.RawMessage     `json:"scan_tags"`
	RoleCredits []json.RawMessage   `json:"role_credits"`
}

type trialTestRelease struct {
	ID    string          `json:"release_id"`
	Files []trialTestFile `json:"files"`
}

type trialTestInput struct {
	Item        string `json:"item_id"`
	Digest      string `json:"digest"`
	Directories []struct {
		ID   string `json:"directory_id"`
		Path string `json:"path"`
	}
	Releases []trialTestRelease
}

type trialTestReport struct {
	Summary app.FillSummary
	Albums  []struct {
		Sample []curation.FillSample
		Input  struct {
			Item     string `json:"item_id"`
			Digest   string
			Releases []trialTestRelease
			ShortID  string            `json:"short_item_id"`
			IDMap    map[string]string `json:"id_map"`
		}
		Attempts []int
		Error    string
		Checks   []curation.FillCheck
		Hints    []json.RawMessage
	}
	Attempts []struct {
		Items  []string
		Answer string `json:"raw_answer"`
		Error  string
		Usage  struct {
			Input  *int64 `json:"input_tokens"`
			Output *int64 `json:"output_tokens"`
		}
	}
}

func (f *trialTestDB) runCommand(t *testing.T, file string, limit, batch int, probe bool, wantExit int) (trialTestReport, app.FillSummary) {
	t.Helper()
	var out, stderr bytes.Buffer
	args := []string{"curation", "fill-trial", "--limit", fmt.Sprint(limit), "--batch", fmt.Sprint(batch), "--out", file}
	if probe {
		args = append(args, "--probe-hints")
	}
	code := runCommand(args, resetPasswordEnv{stdout: &out, stderr: &stderr})
	if code != wantExit {
		t.Errorf("退出码 %d，期望 %d，标准错误 %s，汇总 %s", code, wantExit, &stderr, &out)
	}
	var summary app.FillSummary
	requireFillTrial(t, json.Unmarshal(out.Bytes(), &summary))
	reportPath := filepath.Join(f.data, file)
	data, err := os.ReadFile(reportPath)
	requireFillTrial(t, err)
	info, err := os.Stat(reportPath)
	requireFillTrial(t, err)
	if info.Mode().Perm() != 0600 {
		t.Errorf("报告权限 %o，期望 0600", info.Mode().Perm())
	}
	var report trialTestReport
	requireFillTrial(t, json.Unmarshal(data, &report))
	return report, summary
}

type trialModelStep struct {
	kind, retryAfter string
	probe            bool
}

type trialModelCall struct {
	items []trialTestInput
	at    time.Time
}

type trialModelStub struct {
	mu       sync.Mutex
	requests []trialModelCall
	finished chan struct{}
}

func (s *trialModelStub) calls() []trialModelCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.requests)
}

func (f *trialTestDB) model(t *testing.T, steps ...trialModelStep) *trialModelStub {
	t.Helper()
	stub := &trialModelStub{finished: make(chan struct{}, len(steps)+1)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model      string
			Tools      []json.RawMessage
			ToolChoice json.RawMessage `json:"tool_choice"`
			Messages   []struct{ Role, Content string }
			Search     json.RawMessage `json:"web_search_options"`
		}
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || json.NewDecoder(r.Body).Decode(&request) != nil ||
			request.Model != "fill-trial-model" || len(request.Tools) != 0 || request.ToolChoice != nil || request.Search != nil ||
			len(request.Messages) != 2 || request.Messages[0].Role != "system" || request.Messages[1].Role != "user" {
			t.Error("试填未使用实例配置的零工具模型请求")
			http.Error(w, "合成模型收到无效请求", 400)
			return
		}
		var items []trialTestInput
		if err := json.Unmarshal([]byte(request.Messages[1].Content), &items); err != nil {
			t.Errorf("解析试填模型输入 %v", err)
			http.Error(w, "合成模型收到无效项目", 400)
			return
		}
		stub.mu.Lock()
		i := len(stub.requests)
		stub.requests = append(stub.requests, trialModelCall{items: items, at: time.Now()})
		stub.mu.Unlock()
		if i >= len(steps) {
			t.Error("试填发出了额外的模型请求")
			http.Error(w, "合成模型没有额外预置答复", 400)
			return
		}
		writeTrialModelStep(t, w, items, steps[i])
		stub.finished <- struct{}{}
	}))
	t.Cleanup(server.Close)
	f.exec(t, `INSERT INTO steward_user_settings(user_id,endpoint,protocol,model) VALUES($1,$2,'openai','fill-trial-model')
		ON CONFLICT(user_id) DO UPDATE SET endpoint=EXCLUDED.endpoint`, f.actor, server.URL+"/v1")
	return stub
}

func trialModelRow(item trialTestInput, probe bool) map[string]any {
	row := map[string]any{"digest": item.Digest, "hints": []curation.FillHint{}}
	for _, release := range item.Releases {
		row[release.ID] = map[string]any{
			"album": "无", "album_artist": "无", "year": "无", "album_type": "无",
			"region": "无", "medium": "无", "edition": "无", "catalog_number": "无",
			"barcode": "无", "label": "无", "genre": "无", "release_date": "无",
		}
		for _, file := range release.Files {
			fields := map[string]any{"title": "无", "artist": "无", "isrc": "无"}
			if len(file.RoleCredits) > 0 {
				roles := make(map[string]string, len(file.RoleCredits))
				for i := range file.RoleCredits {
					roles[strconv.Itoa(i)] = "无"
				}
				fields["role_credits"] = roles
			}
			row[file.ID] = fields
		}
	}
	if probe && item.Item == "i1" {
		releaseID := item.Releases[0].ID
		album := row[releaseID].(map[string]any)
		album["album"] = map[string]any{
			"value": "潮线以北",
			"source": map[string]any{
				"kind": "directory_path", "id": item.Directories[1].ID, "tag": "",
				"encoding": "", "segment": 1, "quote": "潮线以北",
			},
		}
		row["hints"] = []curation.FillHint{{Release: releaseID, Origin: "memory", MBID: fillTestReleaseMBID, Entity: "release"}}
	}
	return row
}

// failure 返回错误步骤的 HTTP 状态和错误码；状态为 0 的步骤以流式答复返回，并带一份用量。
func (step trialModelStep) failure() (int, string) {
	switch step.kind {
	case "timeout":
		return http.StatusRequestTimeout, "timeout_error"
	case "rate":
		return http.StatusTooManyRequests, "rate_limit_exceeded"
	case "server":
		return http.StatusServiceUnavailable, "server_error"
	case "auth":
		return http.StatusUnauthorized, "authentication_error"
	case "quota":
		return http.StatusTooManyRequests, "insufficient_quota"
	}
	return 0, ""
}

func writeTrialModelStep(t *testing.T, w http.ResponseWriter, items []trialTestInput, step trialModelStep) {
	t.Helper()
	if status, code := step.failure(); status != 0 {
		if step.retryAfter != "" {
			w.Header().Set("Retry-After", step.retryAfter)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"error":{"code":%q,"message":"合成模型故障"}}`, code)
		return
	}
	rows := make(map[string]map[string]any, len(items))
	for _, item := range items {
		rows[item.Item] = trialModelRow(item, step.probe)
	}
	answer, err := json.Marshal(map[string]any{"items": rows})
	if err != nil {
		t.Errorf("编码合成模型答复 %v", err)
		http.Error(w, "编码合成模型答复失败", 500)
		return
	}
	finish := "stop"
	switch step.kind {
	case "invalid":
		answer = []byte(`{"items":"错误整批"}`)
	case "truncated":
		finish = "length"
	case "interrupted":
		finish = ""
		answer = []byte("合成部分文本")
	}
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":13,\"completion_tokens\":7}}\n\n", answer, finish)
	if step.kind != "interrupted" {
		fmt.Fprint(w, "data: [DONE]\n\n")
	}
}

func TestPostgreSQLFillTrialBatchRecovery(t *testing.T) {
	f := newTrialTestDB(t)
	for i := 1; i <= 3; i++ {
		f.seed(t, trialAlbumWithShape(i, fmt.Sprintf("批次专辑%d", i), "unmatched", ""))
	}
	// 临时错误的短重试在一次调用内完成（provider.BackgroundRetry，与修正和管家会话共用）：
	// steps 与 items 按出站请求逐个列出，attempts 是报告每次调用对应的最后一次出站序号。
	for _, tc := range []struct {
		name      string
		steps     []trialModelStep
		items     [][]string
		attempts  []int
		codes     []string
		rowErrors []string
		exit      int
	}{
		{"格式错后依次对半拆", []trialModelStep{{kind: "invalid"}, {kind: "invalid"}, {}, {}, {}},
			[][]string{{"i1", "i2", "i3"}, {"i1", "i2"}, {"i1"}, {"i2"}, {"i3"}}, []int{0, 1, 2, 3, 4},
			[]string{"invalid_batch", "invalid_batch", "", "", ""}, []string{"", "", ""}, 0},
		{"可解析的截断答复仍拆批", []trialModelStep{{kind: "truncated"}, {}, {kind: "truncated"}},
			[][]string{{"i1", "i2", "i3"}, {"i1", "i2"}, {"i3"}}, []int{0, 1, 2},
			[]string{"output_limit", "", "output_limit"}, []string{"", "", "output_limit"}, 1},
		{"暂时限流和服务端故障后成功", []trialModelStep{{kind: "rate", retryAfter: "1"}, {kind: "server"}, {}},
			[][]string{{"i1", "i2", "i3"}, {"i1", "i2", "i3"}, {"i1", "i2", "i3"}}, []int{2},
			[]string{""}, []string{"", "", ""}, 0},
		{"上游超时和流中断后成功", []trialModelStep{{kind: "timeout"}, {kind: "interrupted"}, {}},
			[][]string{{"i1", "i2", "i3"}, {"i1", "i2", "i3"}, {"i1", "i2", "i3"}}, []int{2},
			[]string{""}, []string{"", "", ""}, 0},
		{"连续失败用尽短重试", []trialModelStep{{kind: "server"}, {kind: "server"}, {kind: "server"}, {kind: "server"}, {kind: "server"}},
			[][]string{{"i1", "i2", "i3"}, {"i1", "i2", "i3"}, {"i1", "i2", "i3"}, {"i1", "i2", "i3"}, {"i1", "i2", "i3"}}, []int{4},
			[]string{"temporary"}, []string{"temporary", "temporary", "temporary"}, 1},
		{"认证失败不重试", []trialModelStep{{kind: "auth"}},
			[][]string{{"i1", "i2", "i3"}}, []int{0}, []string{"configuration"}, []string{"configuration", "configuration", "configuration"}, 1},
		{"明确余额不足不重试", []trialModelStep{{kind: "quota"}},
			[][]string{{"i1", "i2", "i3"}}, []int{0}, []string{"provider_quota"}, []string{"provider_quota", "provider_quota", "provider_quota"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := f.model(t, tc.steps...)
			report, summary := f.runCommand(t, tc.name+".json", 3, 3, false, tc.exit)
			calls := stub.calls()
			if len(report.Attempts) != len(tc.codes) || len(calls) != len(tc.items) || len(report.Albums) != 3 {
				t.Fatalf("记录 %d 次调用和 %d 个项目，模型出站 %d，期望 %d 次调用、3 个项目、%d 次出站",
					len(report.Attempts), len(report.Albums), len(calls), len(tc.codes), len(tc.items))
			}
			restore := func(call trialModelCall) (got, restored []string) {
				for _, item := range call.items {
					got = append(got, item.Item)
					for _, row := range report.Albums {
						if row.Input.ShortID == item.Item {
							if row.Input.Digest != item.Digest {
								t.Errorf("拆批后摘要变化 %s", item.Item)
							}
							restored = append(restored, row.Input.Item)
						}
					}
				}
				return got, restored
			}
			for i, call := range calls {
				if got, _ := restore(call); !slices.Equal(got, tc.items[i]) {
					t.Errorf("第 %d 次出站项目 %v，期望 %v", i, got, tc.items[i])
				}
			}
			var input, output int64
			missing := 0
			first := 0
			for i, attempt := range report.Attempts {
				last := tc.attempts[i]
				// 一次调用合计其中各次出站的用量，只有错误状态的出站没有用量。
				var used int64
				for _, step := range tc.steps[first : last+1] {
					if status, _ := step.failure(); status == 0 {
						used++
					}
				}
				first = last + 1
				input, output = input+13*used, output+7*used
				if used == 0 {
					missing++
				}
				if _, restored := restore(calls[last]); !slices.Equal(attempt.Items, restored) || attempt.Error != tc.codes[i] {
					t.Errorf("第 %d 次调用报告 %+v，期望项目 %v、错误 %q", i, attempt, restored, tc.codes[i])
				}
				switch tc.steps[last].kind {
				case "invalid":
					if attempt.Answer != `{"items":"错误整批"}` || attempt.Usage.Input == nil || attempt.Usage.Output == nil {
						t.Errorf("格式错误的原文或用量丢失 %+v", attempt)
					}
				case "", "truncated":
					if !json.Valid([]byte(attempt.Answer)) || attempt.Usage.Input == nil || attempt.Usage.Output == nil ||
						*attempt.Usage.Input != 13*used || *attempt.Usage.Output != 7*used {
						t.Errorf("正常或截断的原文和用量错误 %+v，期望 %d 次出站的用量合计", attempt, used)
					}
				}
			}
			if summary.InputTokens != input || summary.OutputTokens != output || summary.MissingUsage != missing {
				t.Errorf("调用用量未正确汇总 %+v，期望输入 %d、输出 %d、缺用量 %d", summary, input, output, missing)
			}
			for i, row := range report.Albums {
				var expectedAttempts []int
				for j, last := range tc.attempts {
					if slices.Contains(tc.items[last], row.Input.ShortID) {
						expectedAttempts = append(expectedAttempts, j)
					}
				}
				if row.Error != tc.rowErrors[i] || !slices.Equal(row.Attempts, expectedAttempts) {
					t.Errorf("第 %d 项错误 %q、调用号 %v，期望 %q、%v", i, row.Error, row.Attempts, tc.rowErrors[i], expectedAttempts)
				}
			}
			if tc.steps[0].retryAfter != "" {
				// 第一次按 Retry-After 等一秒；第二次没有 Retry-After，按退避等 600 毫秒。
				first := calls[1].at.Sub(calls[0].at)
				second := calls[2].at.Sub(calls[1].at)
				if first < time.Second || second < 600*time.Millisecond {
					t.Errorf("重试等待违反 Retry-After 或退避，间隔 %v、%v", first, second)
				}
			}
		})
	}
	t.Run("等待重试时取消", func(t *testing.T) {
		stub := f.model(t, trialModelStep{kind: "rate", retryAfter: "4"})
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		done := make(chan int, 1)
		var stderr bytes.Buffer
		go func() {
			done <- runFillTrial(ctx, []string{"--limit", "1", "--out", "cancel.json"}, &bytes.Buffer{}, &stderr)
		}()
		select {
		case <-stub.finished:
		case <-ctx.Done():
			t.Fatal("模拟模型未收到首次试填请求")
		}
		select {
		case <-time.After(150 * time.Millisecond):
		case <-done:
			t.Fatalf("等待 Retry-After 前提前退出 %s", &stderr)
		}
		cancel()
		select {
		case exit := <-done:
			if exit != 1 || len(stub.calls()) != 1 {
				t.Fatalf("取消后退出码=%d，模型调用=%d，错误=%s", exit, len(stub.calls()), &stderr)
			}
		case <-time.After(time.Second):
			t.Fatal("取消后命令未及时退出")
		}
		if _, err := os.Stat(filepath.Join(f.data, "cancel.json")); !os.IsNotExist(err) {
			t.Errorf("取消后留下报告 %v", err)
		}
	})
	t.Run("配置缺失不重试", func(t *testing.T) {
		f.exec(t, `DELETE FROM steward_user_settings WHERE user_id=$1`, f.actor)
		report, _ := f.runCommand(t, "not-configured.json", 1, 1, false, 1)
		if len(report.Attempts) != 1 || len(report.Albums) != 1 ||
			report.Attempts[0].Error != "not_configured" || report.Albums[0].Error != "not_configured" {
			t.Errorf("未配置的调用和行错误 %+v", report)
		}
	})
}
