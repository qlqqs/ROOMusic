package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	curationhttp "github.com/qlqq/roomusic/backend/internal/curation/httpapi"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/coverartarchive"
	"github.com/qlqq/roomusic/backend/internal/sources/lrclib"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

func TestPostgreSQLSearch3EmptyUnprojectedPages(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	// 四个在场曲目缺少搜索投影，令第二页跨段，第三页从后一段开始。
	missingProjection := []string{f.tracks["Cue One"], f.tracks["Maple Song"], f.tracks["Overture"], f.tracks["Blue Song"]}
	mustExec(t, f.app, `DELETE FROM catalog_projection_subject_state WHERE subject_kind='track' AND subject_id=ANY($1::uuid[])`, missingProjection)
	slices.Sort(missingProjection)
	var songs, artists, albums []string
	for offset := 0; offset < 10; offset += 2 {
		page := strconv.Itoa(offset)
		got := subsonicBrowseResult[protocol.SearchResult](t, f, "json", "search3", "searchResult3",
			"query", "", "songCount", "2", "songOffset", page, "artistCount", "2", "artistOffset", page,
			"albumCount", "2", "albumOffset", page)
		for _, song := range got.Songs {
			songs = append(songs, song.ID)
		}
		for _, artist := range got.Artists {
			artists = append(artists, artist.ID)
		}
		for _, album := range got.Albums {
			albums = append(albums, album.ID)
		}
	}
	if len(songs) != 7 || !slices.Equal(songs[3:], missingProjection) {
		t.Fatalf("未投影曲目的分页结果 %v，期望最后四首为 %v", songs, missingProjection)
	}
	var wantSongs, wantArtists, wantAlbums []string
	for name, id := range f.tracks {
		if name != "Deluxe Bonus" {
			wantSongs = append(wantSongs, id)
		}
	}
	for _, id := range f.artists {
		wantArtists = append(wantArtists, id)
	}
	for name, ids := range f.albums {
		if name != subsonicAlt {
			wantAlbums = append(wantAlbums, ids.group)
		}
	}
	for _, row := range []struct {
		name      string
		got, want []string
	}{{"歌曲", songs, wantSongs}, {"艺人", artists, wantArtists}, {"专辑", albums, wantAlbums}} {
		slices.Sort(row.got)
		slices.Sort(row.want)
		if !slices.Equal(row.got, row.want) {
			t.Errorf("%s的逐页结果 %v，期望 %v", row.name, row.got, row.want)
		}
	}
}

func TestPostgreSQLSubsonicIndexesIfModifiedSince(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	read := func(since int64) *protocol.Indexes {
		t.Helper()
		r := requestSubsonic(f.app, http.MethodGet, "getIndexes", f.params("json", "ifModifiedSince", strconv.FormatInt(since, 10)))
		var wire struct {
			Response struct {
				Status  string            `json:"status"`
				Indexes *protocol.Indexes `json:"indexes"`
			} `json:"subsonic-response"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &wire); err != nil || r.Code != http.StatusOK || wire.Response.Status != "ok" {
			t.Fatalf("getIndexes %d：HTTP %d %s，%v", since, r.Code, r.Body, err)
		}
		return wire.Response.Indexes
	}
	first := read(0)
	if first == nil || first.LastModified <= 0 {
		t.Fatalf("首次索引响应 %+v", first)
	}
	older := read(first.LastModified - 1)
	if !reflect.DeepEqual(first, older) {
		t.Fatalf("较旧时间的响应 %+v，期望 %+v", older, first)
	}
	holder, err := f.app.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	if _, err := holder.Exec(`LOCK TABLE artist_profiles IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	// 版本和时间均命中时，即使艺人资料表被独占也应直接返回。
	cached := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		cached <- requestSubsonic(f.app, http.MethodGet, "getIndexes", f.params("json", "ifModifiedSince", strconv.FormatInt(first.LastModified, 10)))
	}()
	select {
	case r := <-cached:
		if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `"status":"ok"`) || strings.Contains(r.Body.String(), `"indexes"`) {
			t.Fatalf("缓存命中响应 %d %s", r.Code, r.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("缓存命中仍等待艺人资料表")
	}
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	mustExec(t, f.app, `UPDATE artist_profiles SET effective_display_name='New Display Name' WHERE artist_id=$1`, f.artists["Zenith Group"])
	changed := read(first.LastModified)
	if changed == nil || changed.LastModified <= first.LastModified {
		t.Fatalf("艺人资料写入后的索引 %+v，旧版本 %d", changed, first.LastModified)
	}
	visible := false
	for _, index := range changed.Artists.Indexes {
		for _, artist := range index.Artists {
			visible = visible || artist.ID == f.artists["Zenith Group"] && artist.Name == "New Display Name"
		}
	}
	if !visible || read(changed.LastModified) != nil {
		t.Fatal("版本变更后的内容或条件请求不符")
	}
	// 内容未变的写入允许重算，但不能推进客户端看到的时间。
	mustExec(t, f.app, `UPDATE releases SET edit_revision=edit_revision+1 WHERE id=$1`, f.albums[subsonicBlue].release)
	if read(changed.LastModified) != nil {
		t.Fatal("仅更新修订号改变了索引的修改时间")
	}
}

func TestPostgreSQLCatalogTotalsAndDefaultAlbumPages(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	const totalsPath = "/api/v1/catalog/totals"
	const albumsPath = "/api/v1/release-groups"
	// 关注项只来自 A 的非代表版本，隐藏组的关注项不计入。
	alternate, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{
		groupID: f.groupA, title: "Z 另一版本", artist: "Artist A", tracks: []string{"present", "missing"}, uncertain: 1,
	})
	mustExec(t, app, `UPDATE release_groups SET default_release_id=$1 WHERE id=$2`, f.a, f.groupA)
	testsupport.PendingArtworkFixture(t, app.database, alternate, f.hidden)
	testsupport.CompleteAttentionFixture(t, app.database, alternate, f.hidden)
	var totals catalog.LibraryTotals
	r := app.request(t, http.MethodGet, totalsPath, nil, nil, nil)
	requireAPIError(t, r, http.StatusUnauthorized, "unauthorized")
	getJSON(t, app, &f.ordinary, totalsPath, &totals)
	var all, attention, outside releaseGroupListResponse
	getJSON(t, app, &f.ordinary, albumsPath, &all)
	getJSON(t, app, &f.ordinary, albumsPath+"?attention=required&page_size=1", &attention)
	getJSON(t, app, &f.ordinary, albumsPath+"?page=100&page_size=1", &outside)
	if totals.Total != 2 || totals.Attention != 1 || totals.Total != all.Pagination.Total || totals.Attention != attention.Pagination.Total ||
		outside.Pagination.Total != totals.Total || outside.Items == nil || len(outside.Items) != 0 {
		t.Fatalf("统计 %+v，列表 %+v，关注 %+v，越界 %+v", totals, all.Pagination, attention.Pagination, outside)
	}
	if len(all.Items) != 2 || all.Items[0].Representative.ID != f.a || all.Items[1].Representative.ID != f.b {
		t.Fatalf("默认专辑列表顺序不符：%+v", all.Items)
	}
	for i, want := range all.Items {
		var got releaseGroupListResponse
		getJSON(t, app, &f.ordinary, albumsPath+"?page="+strconv.Itoa(i+1)+"&page_size=1", &got)
		if got.Pagination.Total != totals.Total || !reflect.DeepEqual(got.Items, []catalog.ReleaseGroupSummary{want}) {
			t.Fatalf("专辑第 %d 页=%+v，期望单项 %+v", i+1, got, want)
		}
	}
}

// 跟踪真实进度聚合 SQL。DescribeExec 本身不会在会话中留下可查询的预处理语句。
type progressSQLTrace struct {
	mu      sync.Mutex
	queries []string
}

func (p *progressSQLTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if strings.Contains(q.SQL, "curation_work_states") && strings.Contains(q.SQL, "count(*) FILTER") {
		p.mu.Lock()
		p.queries = append(p.queries, q.SQL)
		p.mu.Unlock()
	}
	return ctx
}

func (*progressSQLTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func tracedProgressWriter(t *testing.T, app *integrationTestApplication) (*curation.Writer, *progressSQLTrace) {
	t.Helper()
	conn, err := app.database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	trace := &progressSQLTrace{}
	var cfg *pgx.ConnConfig
	if err := conn.Raw(func(raw any) error {
		cfg = raw.(*stdlib.Conn).Conn().Config()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	cfg.Tracer = trace
	db := stdlib.OpenDB(*cfg)
	t.Cleanup(func() { _ = db.Close() })
	return curation.NewWriter(db, app.dataDirectory, nil), trace
}

type progressModelProbe struct {
	curation.ModelScheduler
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (m *progressModelProbe) ModelStatus(ctx context.Context) (curation.ModelProgress, error) {
	if m.calls.Add(1) == 1 {
		close(m.started)
	}
	select {
	case <-m.release:
		return curation.ModelProgress{State: "unavailable"}, nil
	case <-ctx.Done():
		return curation.ModelProgress{}, ctx.Err()
	}
}

func (m *progressModelProbe) Wake() {}

func TestPostgreSQLProgressCoalescesTenRequests(t *testing.T) {
	f := newCurationFixture(t)
	model := &progressModelProbe{started: make(chan struct{}), release: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	mux := http.NewServeMux()
	writer, trace := tracedProgressWriter(t, f.application)
	curationhttp.New(writer, nil, nil, nil, model, nil, nil,
		curation.RuleVersions{ExternalMatchRule: program.MatchRuleVersion},
		identity.NewGuard(f.application.database, false, ""), nil).Register(mux)
	const path = "/api/v1/admin/curation/progress"
	request := func(method, path, body string, lang i18n.Locale) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(i18n.WithLocale(ctx, lang), method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: f.admin.token})
		req.Host = "roomusic.test"
		req.Header.Set("Origin", f.application.origin)
		req.Header.Set("Content-Type", "application/json")
		r := httptest.NewRecorder()
		mux.ServeHTTP(r, req)
		return r
	}
	const requests = 10
	start := make(chan struct{})
	entered := make(chan struct{}, requests)
	responses := make(chan *httptest.ResponseRecorder, requests)
	for i := 0; i < requests; i++ {
		go func() {
			<-start
			entered <- struct{}{}
			responses <- request(http.MethodGet, path, "", i18n.ZhCN)
		}()
	}
	close(start)
	for i := 0; i < requests; i++ {
		<-entered
	}
	select {
	case <-model.started:
	case <-ctx.Done():
		t.Fatal("进度计算没有开始")
	}
	// 保持首个计算挂起，让并发请求经过鉴权并等待同一结果。
	select {
	case r := <-responses:
		t.Fatalf("首个计算放行前已有响应 %d：%s", r.Code, r.Body)
	case <-time.After(150 * time.Millisecond):
	}
	close(model.release)
	want, err := f.writer.Progress(t.Context(), program.MatchRuleVersion, nil)
	if err != nil {
		t.Fatal(err)
	}
	var body string
	for i := 0; i < requests; i++ {
		select {
		case r := <-responses:
			var got curation.Progress
			if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil || r.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
				t.Fatalf("进度响应 %d：%s，错误 %v，期望 %+v", r.Code, r.Body, err, want)
			}
			if i == 0 {
				body = r.Body.String()
			} else if r.Body.String() != body {
				t.Fatal("并发进度响应不一致")
			}
		case <-ctx.Done():
			t.Fatalf("只收到 %d 个进度响应", i)
		}
	}
	if calls := model.calls.Load(); calls != 1 || len(trace.queries) != 1 {
		t.Fatalf("十个并发请求执行 %d 次模型状态读取、%d 次进度聚合，期望各一次", calls, len(trace.queries))
	}
	if r := request(http.MethodGet, path, "", i18n.En); r.Code != http.StatusOK || model.calls.Load() != 2 {
		t.Fatalf("不同语言应有单独计算，HTTP %d，累计 %d 次", r.Code, model.calls.Load())
	}
	if r := request(http.MethodPut, curationBase+"/settings", `{"enabled":true}`, i18n.ZhCN); r.Code != http.StatusOK {
		t.Fatalf("更新整理设置 HTTP %d：%s", r.Code, r.Body)
	}
	if r := request(http.MethodGet, path, "", i18n.ZhCN); r.Code != http.StatusOK || model.calls.Load() != 3 {
		t.Fatalf("管理写入后应重新计算，HTTP %d，累计 %d 次", r.Code, model.calls.Load())
	}
}

func TestPostgreSQLReleaseDetailReadOnlyAndMatchNamesPatrol(t *testing.T) {
	var httpReads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpReads.Add(1)
		http.Error(w, "synthetic upstream", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	f := newProgramFixture(t, WithCurationSources(
		musicbrainz.Options{BaseURL: server.URL, NewClient: b3HTTPClient(server), Limiter: sources.NewLimiter(0, nil, nil)},
		coverartarchive.Options{}, lrclib.Options{}))
	f.enable(t)
	f.sourceEnabled(t, "coverartarchive", false)
	f.sourceEnabled(t, "lrclib", false)
	app := f.application
	track, trackTitle := externalTrack(t, app, f.a)
	remote := programAlbum("ALBUM A", "ARTIST A")
	remote.Media[0].Tracks[0].Title = trackTitle
	f.source.releases[remote.ID] = remote
	mustExec(t, app, `UPDATE tracks SET duration_seconds=100 WHERE id=$1`, track)
	refreshFixtureLayers(t, app, f.a)
	basis := curationCApplyLinks(t, f.curationFixture, curationCLinkRequest(f.a, "",
		curationCLink("release", f.a, remote.ID), curationCLink("track", track, remote.Media[0].Tracks[0].RecordingID))).OperationID
	// 为本地清理范围提供真实的并列候选，使这一轮能进入匹配名巡检。
	mustExec(t, app, `UPDATE release_field_decisions SET reason='tied_candidates' WHERE release_id=$1`, f.a)
	// 合成旧库已完成的识别状态，使匹配名由巡检独立补写。
	entries, err := f.writer.LoadCurationEvidence(t.Context(), []string{f.a})
	requireCurationOK(t, err)
	e := entries[f.a]
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, curation.WorkState{
		Subject: "release", TargetID: f.a, Status: "matched", RuleVersion: program.MatchRuleVersion,
		LocalRuleVersion: program.LocalRuleVersion, MatchRuleVersion: program.MatchRuleVersion,
		FileDigest: e.FileDigest, InputDigest: program.ReleaseDigest(e),
		IdentityDigest: program.IdentityDigest(e), GapDigest: program.GapDigest(e),
		Result: json.RawMessage(`{"mode":"album","method":"barcode","track_fields":"done","artist_links":"done","release_merge":"done"}`),
	}))
	match := program.NewModelMatcher(app.database, f.writer, f.gate)
	read := func() []catalog.MatchName {
		t.Helper()
		var detail struct {
			Names []catalog.MatchName `json:"musicbrainz_names"`
		}
		getJSON(t, app, &f.admin, "/api/v1/releases/"+f.a, &detail)
		return detail.Names
	}
	// 让该夹具的每条新连接默认只读，实际 HTTP 详情仍需成功。
	app.database.SetMaxOpenConns(1)
	conn, err := app.database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(t.Context(), `SET default_transaction_read_only=on`); err != nil {
		conn.Close()
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if result := read(); len(result) != 0 || httpReads.Load() != 0 {
		t.Fatalf("详情请求出现未补写的匹配名或外部读取：%+v，出站 %d 次", result, httpReads.Load())
	}
	mustExec(t, app, `SET default_transaction_read_only=off`)
	app.database.SetMaxOpenConns(32)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_match_names WHERE release_id=$1`, f.a)
	opts := f.clock.options()
	var patrolCalls atomic.Int32
	opts.RefreshMatchNames = func(ctx context.Context, release string) error {
		if release == f.a {
			patrolCalls.Add(1)
		}
		return match.RefreshMatchNames(ctx, release)
	}
	f.startWithOptions(t, opts)
	f.clock.wait(t)
	if patrolCalls.Load() != 1 || f.source.callCount("ReleaseByID") != 1 {
		t.Fatalf("后台巡检 %d 次、读取 MusicBrainz %d 次，期望各一次", patrolCalls.Load(), f.source.callCount("ReleaseByID"))
	}
	names := read()
	var title, artist bool
	for _, name := range names {
		if name.BasisOperationID != basis {
			t.Errorf("巡检写入的匹配名依据不符：%+v", name)
		}
		title = title || name.TargetID == f.a && name.Field == "title" && name.MusicBrainzValue == remote.Title
		artist = artist || name.TargetID == f.a && name.Field == "album_artist" && name.MusicBrainzValue == remote.Artists[0].Name
	}
	if !title || !artist || httpReads.Load() != 0 || f.source.callCount("ReleaseByID") != 1 {
		t.Fatalf("详情未读取巡检补写的名称：%+v", names)
	}
}

// 为在场发行写入发行与曲目对应，并合成旧库已完成的识别状态，使匹配名只能由巡检补写。
func seedMatchNamesPatrolRelease(t *testing.T, f *programFixture, release, title, artist string) {
	t.Helper()
	app := f.application
	track, trackTitle := externalTrack(t, app, release)
	remote := programAlbum(title, artist)
	remote.Media[0].Tracks[0].Title = trackTitle
	f.source.releases[remote.ID] = remote
	mustExec(t, app, `UPDATE tracks SET duration_seconds=100 WHERE id=$1`, track)
	refreshFixtureLayers(t, app, release)
	curationCApplyLinks(t, f.curationFixture, curationCLinkRequest(release, "",
		curationCLink("release", release, remote.ID), curationCLink("track", track, remote.Media[0].Tracks[0].RecordingID)))
	mustExec(t, app, `UPDATE release_field_decisions SET reason='tied_candidates' WHERE release_id=$1`, release)
	entries, err := f.writer.LoadCurationEvidence(t.Context(), []string{release})
	requireCurationOK(t, err)
	e := entries[release]
	requireCurationOK(t, curation.SaveWorkState(t.Context(), app.database, curation.WorkState{
		Subject: "release", TargetID: release, Status: "matched", RuleVersion: program.MatchRuleVersion,
		LocalRuleVersion: program.LocalRuleVersion, MatchRuleVersion: program.MatchRuleVersion,
		FileDigest: e.FileDigest, InputDigest: program.ReleaseDigest(e),
		IdentityDigest: program.IdentityDigest(e), GapDigest: program.GapDigest(e),
		Result: json.RawMessage(`{"mode":"album","method":"barcode","track_fields":"done","artist_links":"done","release_merge":"done"}`),
	}))
}

// 曲目全部缺失的发行不进入匹配名巡检，同一轮的在场发行照常补写；文件恢复后再次被选中。
func TestPostgreSQLMatchNamesPatrolSkipsMissingReleases(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	f.sourceEnabled(t, "coverartarchive", false)
	f.sourceEnabled(t, "lrclib", false)
	app := f.application
	tracksOf := `medium_id IN (SELECT id FROM media WHERE release_id=$1)`
	// 夹具里 B 的曲目已缺失；先恢复在场写入对应，再标回缺失，模拟对应之后文件消失。
	mustExec(t, app, `UPDATE tracks SET source_status='present' WHERE `+tracksOf, f.b)
	seedMatchNamesPatrolRelease(t, f, f.a, "ALBUM A", "ARTIST A")
	seedMatchNamesPatrolRelease(t, f, f.b, "ALBUM B", "ARTIST B")
	mustExec(t, app, `UPDATE tracks SET source_status='missing' WHERE `+tracksOf, f.b)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_match_names WHERE release_id IN ($1,$2)`, f.a, f.b)

	match := program.NewModelMatcher(app.database, f.writer, f.gate)
	var mu sync.Mutex
	calls := map[string]int{}
	var failures []string
	snapshot := func() (map[string]int, []string) {
		mu.Lock()
		defer mu.Unlock()
		return maps.Clone(calls), slices.Clone(failures)
	}
	opts := f.clock.options()
	opts.RefreshMatchNames = func(ctx context.Context, release string) error {
		err := match.RefreshMatchNames(ctx, release)
		mu.Lock()
		calls[release]++
		if err != nil {
			failures = append(failures, release+": "+err.Error())
		}
		mu.Unlock()
		return err
	}
	f.startWithOptions(t, opts)
	f.clock.wait(t)
	got, errs := snapshot()
	if got[f.b] != 0 || len(errs) != 0 || got[f.a] != 1 {
		t.Fatalf("巡检调用 %v（A=%s，B=%s），错误 %v；期望只补写在场的 A 一次、不报错", got, f.a, f.b, errs)
	}
	b3RequireCount(t, app, 2, `SELECT count(*) FROM curation_match_names WHERE release_id=$1 AND target_type='release'`, f.a)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_match_names WHERE release_id=$1`, f.b)

	mustExec(t, app, `UPDATE tracks SET source_status='present' WHERE `+tracksOf, f.b)
	f.clock.advance(t, 6*time.Hour)
	if got, errs := snapshot(); got[f.b] != 1 || len(errs) != 0 {
		t.Fatalf("B 恢复在场后巡检调用 %v，错误 %v；期望补写 B 一次", got, errs)
	}
}

func TestPostgreSQLDiscoveryUnchangedPatrolSkipsCatalogWriteLock(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	mustExec(t, app, `UPDATE curation_settings SET model='synthetic' WHERE id=1`)
	external := uuid.New()
	for i, release := range []string{f.a, f.b} {
		mustExec(t, app, `UPDATE tracks SET disc_number=$2 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, release, i+1)
		seedReleaseMergeLink(t, f, release, external, uuid.New(), 2, 2)
	}
	discoverReleaseMerge(t, f, external)
	item := requireReleaseMergeItem(t, f, f.a, f.b, external, false)
	// 写入巡检标记后移走 evidence 的列名。物化列依然可用，引用原列的查询会失败。
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_merge_patrol WHERE external_id=$1`, external)
	mustExec(t, app, `ALTER TABLE curation_pending_items RENAME COLUMN evidence TO synthetic_evidence`)
	holder, err := app.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	if err := governance.LockCatalogWrites(t.Context(), holder); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := f.writer.AdvanceReleaseMergeQueues(ctx, program.StoredRuleVersion); err != nil {
		t.Fatalf("未变化的组巡检等待写锁或读取了 evidence：%v", err)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_pending_items WHERE id=$1 AND status='waiting_model'`, item.ID)
}

func TestPostgreSQLRootDeleteCompletesAfterClientCancellation(t *testing.T) {
	f := newRootRemovalFixture(t)
	_, root := f.addRoot("cancel-delete")
	album := f.addRelease(root, "断开客户端的专辑", "")
	f.disable(root)
	holder, err := f.app.database.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback()
	if _, err := holder.Exec(`LOCK TABLE library_roots IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	// 用真实 HTTP 客户端取消正在等待锁的请求，等待服务端观察到断开后再放锁。
	finished := make(chan struct{})
	disconnected := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stop := context.AfterFunc(r.Context(), func() { close(disconnected) })
		defer stop()
		defer close(finished)
		f.app.handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	defer holder.Rollback()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	const key = "cancel-delete-request"
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, server.URL+libraryRootsAPI+"/"+root, strings.NewReader(`{"expected_revision":2}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "roomusic.test"
	req.Header.Set("Origin", f.app.origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: f.admin.token})
	clientDone := make(chan error, 1)
	go func() {
		response, err := server.Client().Do(req)
		if response != nil {
			response.Body.Close()
		}
		clientDone <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting bool
		err := f.app.database.QueryRow(`SELECT EXISTS (
 SELECT FROM pg_locks locks JOIN pg_stat_activity activity USING(pid)
 WHERE NOT locks.granted AND locks.relation='library_roots'::regclass AND activity.datname=current_database())`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("删除未等待本测试的目录表锁：%s", describeDatabaseSessions(f.app.database))
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-clientDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("取消后客户端错误 %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("取消后客户端没有断开")
	}
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("服务端未观察到客户端断开")
	}
	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("客户端断开后删除没有完成")
	}
	b3RequireCount(t, f.app, 0, `SELECT count(*) FROM library_roots WHERE id=$1`, root)
	b3RequireCount(t, f.app, 0, `SELECT count(*) FROM tracks WHERE id=$1`, album.track)
	b3RequireCount(t, f.app, 1, `SELECT count(*) FROM library_root_operations WHERE operation_type='remove' AND idempotency_key=$1`, key)
	if replay := f.remove(root, 2, key); replay.Code != http.StatusOK || decodeJSONMap(t, replay)["status"] != "removed" {
		t.Fatalf("断开后的幂等重放 %d：%s", replay.Code, replay.Body)
	}
}
