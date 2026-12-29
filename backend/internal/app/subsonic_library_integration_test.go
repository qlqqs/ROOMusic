package app

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/buildinfo"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	subsonicauth "github.com/qlqq/roomusic/backend/internal/subsonic/auth"
	subsonicapi "github.com/qlqq/roomusic/backend/internal/subsonic/httpapi"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

func TestPostgreSQLSubsonicSongsByGenrePagination(t *testing.T) {
	f := newSubsonicBrowseFixture(t)
	f.publish(t)
	// 保留真实扫描的 Rock 与 Jazz 专辑，在 Rock 专辑中增加足够曲目以验证 500 条上限。
	mustExec(t, f.app, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,source_kind,observed_at)
 SELECT gen_random_uuid(),t.medium_id,n+1,'Genre Song '||lpad(n::text,3,'0'),t.artist,t.disc_number,t.source_root_id,
 'maple/bulk-'||n||'.flac','present','physical',now()
 FROM tracks t CROSS JOIN generate_series(1,501) n WHERE t.id=$1::uuid`, f.tracks["Maple Song"])
	refreshFixtureLayers(t, f.app, f.albums[subsonicMaple].release)

	list := func(t *testing.T, genre string, fields ...string) []protocol.Song {
		t.Helper()
		fields = append([]string{"genre", genre, "musicFolderId", "1"}, fields...)
		return subsonicBrowseResult[protocol.RandomSongs](t, f, "json", "getSongsByGenre", "songsByGenre", fields...).Songs
	}
	checkPage := func(t *testing.T, songs []protocol.Song, want []string) {
		t.Helper()
		if len(songs) != len(want) {
			t.Fatalf("分页返回 %d 首歌，期望 %d", len(songs), len(want))
		}
		for i, song := range songs {
			if song.ID == "" || song.Genre != "Rock" || song.Title != want[i] {
				t.Fatalf("第 %d 首歌为 %q（%s），期望 Rock 曲目 %q", i, song.Title, song.Genre, want[i])
			}
		}
	}
	bulkTitles := make([]string, 501)
	for i := range bulkTitles {
		bulkTitles[i] = fmt.Sprintf("Genre Song %03d", i+1)
	}
	checkPage(t, list(t, "Rock"), append([]string{"Maple Song"}, bulkTitles[:9]...))
	checkPage(t, list(t, "Rock", "count", "2", "offset", "9"), bulkTitles[8:10])
	checkPage(t, list(t, "Rock", "count", "501", "offset", "1"), bulkTitles[:500])
	checkPage(t, list(t, "Rock", "count", "1", "offset", "501"), bulkTitles[500:])
	checkPage(t, list(t, "Rock", "offset", "505"), nil)
	if got := subsonicSongIDs(list(t, "Jazz")); !slices.Equal(got, []string{f.tracks["Blue Song"]}) {
		t.Fatalf("Jazz 分页得到 %v，期望只返回 Blue Song", got)
	}
}

func TestPostgreSQLSubsonicScanStatusAndPermissions(t *testing.T) {
	a := newIntegrationTestApplication(t, withPausedScanTimers)
	admin := setupSubsonicAdmin(t, a)
	const member = "subsonic-scan-member"
	createSubsonicMember(t, a, &admin, member)
	root := filepath.Join(a.allowedRoot, "subsonic-scan")
	writeSyntheticTrack(t, filepath.Join(root, "first.flac"), 1, "TITLE=Initial Song")
	createRoot(t, a, admin, root, uuid.New())
	runScan(t, a, &admin)

	call := func(method, username, endpoint string) *httptest.ResponseRecorder {
		return requestSubsonic(a, method, endpoint, subsonicParameters(username, subsonicPassword, "plain"))
	}
	requireStatus := func(response *httptest.ResponseRecorder, scanning bool, count int) {
		t.Helper()
		got := subsonicBrowseJSON[map[string]any](t, response, "scanStatus")
		if got["scanning"] != scanning || got["count"] != float64(count) {
			t.Fatalf("扫描状态为 %v，期望 scanning=%t count=%d", got, scanning, count)
		}
	}
	requireStatus(call(http.MethodGet, member, "getScanStatus"), false, 1)
	writeSyntheticTrack(t, filepath.Join(root, "second.flac"), 2, "TITLE=Added Song")
	gate := newScanFeedbackGate(t, a, "tracks", "INSERT", "NEW.title='Added Song'")
	requireSubsonicFailure(t, call(http.MethodPost, member, "startScan"), http.StatusOK, 50)
	if got := countRows(t, a, "SELECT count(*) FROM scan_runs"); got != 1 {
		t.Fatalf("普通成员请求后扫描记录数为 %d，期望 1", got)
	}

	requireStatus(call(http.MethodPost, subsonicAdmin, "startScan"), true, 1)
	waitScanFeedbackBlockedBy(t, a.database, gate.pid)
	requireStatus(call(http.MethodGet, member, "getScanStatus"), true, 1)
	requireStatus(call(http.MethodPost, subsonicAdmin, "startScan"), true, 1)
	if got := countRows(t, a, "SELECT count(*) FROM scan_runs"); got != 2 {
		t.Fatalf("管理员重复请求后扫描记录数为 %d，期望 2", got)
	}
	gate.release(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := a.app.WaitForScans(ctx); err != nil {
		t.Fatalf("等待 Subsonic 启动的扫描完成：%v", err)
	}
	requireStatus(call(http.MethodGet, member, "getScanStatus"), false, 2)
	runs := listScans(t, a, "", &admin).Items
	if len(runs) != 2 || runs[0]["status"] != "succeeded" || runs[0]["mode"] != "incremental" || runs[0]["trigger"] != "manual" {
		t.Fatalf("网页扫描记录未显示管理员触发的增量扫描成功：%v", runs)
	}
}

func newSubsonicHandlerForFixture(a *integrationTestApplication, browse subsonicapi.Browse) http.Handler {
	mux := http.NewServeMux()
	auth := subsonicauth.New(a.database, nil, identity.NewLoginThrottle(time.Now), nil)
	subsonicapi.Register(mux, auth, identity.NewGuard(a.database, false, a.origin), buildinfo.Current().Version, browse)
	return mux
}

type presentTrackCountProbe struct {
	*sql.DB
	calls   atomic.Int32
	started chan struct{}
	release chan struct{}
}

func (p *presentTrackCountProbe) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if strings.Contains(query, "count(*) FROM tracks WHERE source_status='present'") {
		if p.calls.Add(1) == 1 {
			close(p.started)
		}
		select {
		case <-p.release:
		case <-ctx.Done():
		}
	}
	return p.DB.QueryRowContext(ctx, query, args...)
}

func TestPostgreSQLSubsonicScanStatusCoalescesTenRequests(t *testing.T) {
	a := newIntegrationTestApplication(t, withPausedScanTimers)
	admin := setupSubsonicAdmin(t, a)
	setSubsonicEnabled(t, a, &admin, true)
	root := filepath.Join(a.allowedRoot, "scan-count")
	writeSyntheticTrack(t, filepath.Join(root, "first.flac"), 1, "TITLE=Initial Song")
	createRoot(t, a, admin, root, uuid.New())
	runScan(t, a, &admin)
	writeSyntheticTrack(t, filepath.Join(root, "second.flac"), 2, "TITLE=Pending Song")
	gate := newScanFeedbackGate(t, a, "tracks", "INSERT", "NEW.title='Pending Song'")
	startScanFeedback(t, a, &admin)
	waitScanFeedbackBlockedBy(t, a.database, gate.pid)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	probe := &presentTrackCountProbe{DB: a.database, started: make(chan struct{}), release: make(chan struct{})}
	devices := zones.NewService(a.database, zones.Options{TempDir: a.dataDirectory})
	t.Cleanup(devices.Close)
	store := catalog.NewStore(probe)
	a.handler = newSubsonicHandlerForFixture(a, subsonicapi.Browse{Zones: devices, Catalog: store, Scan: a.app.library, Lifecycle: t.Context()})
	params := subsonicParameters(subsonicAdmin, subsonicPassword, "plain")
	requireSubsonicOK(t, requestSubsonic(a, http.MethodGet, "ping", params))
	path := "/rest/getScanStatus?" + params.Encode()
	responses := make(chan *httptest.ResponseRecorder, 10)
	start := make(chan struct{})
	for range cap(responses) {
		go func() {
			<-start
			response := httptest.NewRecorder()
			a.handler.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
			responses <- response
		}()
	}
	close(start)
	select {
	case <-probe.started:
	case <-ctx.Done():
		t.Fatal("在场曲目计数没有开始")
	}
	// 保持首个查询挂起，让其余请求经过鉴权并等待同一计数。
	select {
	case response := <-responses:
		t.Fatalf("计数放行前已收到响应 %d：%s", response.Code, response.Body)
	case <-time.After(150 * time.Millisecond):
	}
	close(probe.release)
	for range cap(responses) {
		select {
		case response := <-responses:
			got := subsonicBrowseJSON[protocol.ScanStatus](t, response, "scanStatus")
			if want := (protocol.ScanStatus{Scanning: true, Count: 1}); got != want {
				t.Fatalf("扫描期间状态为 %+v，期望 %+v", got, want)
			}
		case <-ctx.Done():
			t.Fatal("等待并发扫描状态响应超时")
		}
	}
	if got := probe.calls.Load(); got != 1 {
		t.Fatalf("10 个并发扫描状态请求执行了 %d 次在场曲目计数，期望 1 次", got)
	}
	// 扫描中修订号变了也沿用 5 秒内的计数，不随每次轮询重算；不在扫描的读取按修订号立即更新。
	mustExec(t, a, `INSERT INTO tracks(id,medium_id,position,title,artist,disc_number,source_root_id,relative_path,source_status,source_kind,observed_at)
 SELECT gen_random_uuid(),medium_id,99,'Direct Song',artist,disc_number,source_root_id,'direct.flac','present','physical',now() FROM tracks WHERE title='Initial Song'`)
	response := requestSubsonic(a, http.MethodGet, "getScanStatus", params)
	if got, want := subsonicBrowseJSON[protocol.ScanStatus](t, response, "scanStatus"), (protocol.ScanStatus{Scanning: true, Count: 1}); got != want {
		t.Errorf("修订号变化后扫描状态为 %+v，期望 %+v", got, want)
	}
	if got := probe.calls.Load(); got != 1 {
		t.Errorf("扫描中修订号变化后共计数 %d 次，期望仍为 1 次", got)
	}
	if got, err := store.PresentTrackCount(ctx); err != nil || got != 2 {
		t.Errorf("直接读取曲目数得到 %d，%v，期望 2", got, err)
	}
}
