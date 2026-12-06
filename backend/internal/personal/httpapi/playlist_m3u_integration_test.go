package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/personal"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const m3uPlaylistsURL = "/api/v1/me/playlists"

type m3uHTTPFixture struct {
	database *sql.DB
	handler  http.Handler
	rootID   string
	mediumID string
	owner    string
	token    string
}

func newM3UHTTPFixture(t *testing.T) *m3uHTTPFixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	database, err := postgres.Open(ctx, postgrestest.NewSchema(t, "roomusic_test_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Error(err)
		}
	})
	mux := http.NewServeMux()
	New(identity.NewGuard(database, false, ""), personal.NewService(database)).Register(mux)
	f := &m3uHTTPFixture{database: database, handler: mux, rootID: uuid.New(), mediumID: uuid.New()}
	groupID, releaseID := uuid.New(), uuid.New()
	f.exec(t, `INSERT INTO library_roots(id,path,status,revision) VALUES($1,'/synthetic-m3u','active',1)`, f.rootID)
	f.exec(t, `INSERT INTO release_groups(id) VALUES($1)`, groupID)
	f.exec(t, `INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory,candidate_anchor,candidate_kind)
		VALUES($1,$2,'合成发行','艺人',$3,'专辑','m3u-test','ordinary_directory')`, releaseID, groupID, f.rootID)
	f.exec(t, `INSERT INTO media(id,release_id,position) VALUES($1,$2,1)`, f.mediumID, releaseID)
	f.owner, f.token = f.user(t, "m3u-owner")
	return f
}

func (f *m3uHTTPFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.database.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *m3uHTTPFixture) user(t *testing.T, username string) (string, string) {
	t.Helper()
	id, token := uuid.New(), identity.GenerateSessionToken()
	f.exec(t, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'test-only','user')`, id, username)
	f.exec(t, `INSERT INTO sessions(token_hash,user_id,expires_at) VALUES($1,$2,NOW()+INTERVAL '1 hour')`, identity.HashSessionToken(token), id)
	return id, token
}

func (f *m3uHTTPFixture) track(t *testing.T, position int, path, title string, seconds int) string {
	t.Helper()
	id := uuid.New()
	f.exec(t, `INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at,source_kind,duration_seconds)
		VALUES($1,$2,$3,$4,'艺人',$5,$6,NOW(),'physical',$7)`, id, f.mediumID, position, title, f.rootID, path, seconds)
	return id
}

func (f *m3uHTTPFixture) request(method, path, contentType, body, key, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://roomusic.test"+path, strings.NewReader(body))
	r.Header.Set("Origin", "http://roomusic.test")
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	r.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

func (f *m3uHTTPFixture) upload(filename, body, key string) *httptest.ResponseRecorder {
	path := m3uPlaylistsURL + "/import"
	if filename != "" {
		path += "?" + url.Values{"filename": {filename}}.Encode()
	}
	return f.request(http.MethodPost, path, "audio/x-mpegurl", body, key, f.token)
}

func (f *m3uHTTPFixture) requireCounts(t *testing.T, playlists, receipts int) {
	t.Helper()
	var actualPlaylists, actualReceipts int
	err := f.database.QueryRow(`SELECT (SELECT count(*) FROM personal_playlists WHERE user_id=$1),
		(SELECT count(*) FROM personal_playlist_requests WHERE user_id=$1)`, f.owner).Scan(&actualPlaylists, &actualReceipts)
	if err != nil {
		t.Fatal(err)
	}
	if actualPlaylists != playlists || actualReceipts != receipts {
		t.Fatalf("歌单 %d 份、收据 %d 份，期望 %d 份与 %d 份", actualPlaylists, actualReceipts, playlists, receipts)
	}
}

func (f *m3uHTTPFixture) requireTrackOrder(t *testing.T, id string, want ...string) {
	t.Helper()
	var encoded []byte
	err := f.database.QueryRow(`SELECT COALESCE(json_agg(track_id::text ORDER BY order_key),'[]'::json)
		FROM personal_playlist_items WHERE user_id=$1 AND playlist_id=$2`, f.owner, id).Scan(&encoded)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("歌单曲目顺序 = %v，期望 %v", got, want)
	}
}

func requireM3UImported(t *testing.T, w *httptest.ResponseRecorder, name string, stats personal.PlaylistImportStats, unmatched ...personal.UnmatchedLine) personal.PlaylistImportResult {
	t.Helper()
	if w.Code != http.StatusCreated || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("导入响应 HTTP %d，头部 %v，内容 %s", w.Code, w.Header(), w.Body)
	}
	var result personal.PlaylistImportResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !uuid.Valid(result.Playlist.ID) || result.Playlist.Name != name || result.Playlist.TrackCount != int64(stats.Imported) {
		t.Errorf("导入歌单 = %+v，期望 %q 与 %d 首", result.Playlist, name, stats.Imported)
	}
	if result.Stats != stats || result.Unmatched == nil || !slices.Equal(result.Unmatched, unmatched) {
		t.Errorf("导入统计 = %+v，未找到 = %+v，期望 %+v 与 %+v", result.Stats, result.Unmatched, stats, unmatched)
	}
	return result
}

func requireM3UError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("HTTP %d，无法解码响应 %q：%v", w.Code, w.Body, err)
	}
	if w.Code != status || envelope.Error.Code != code {
		t.Fatalf("HTTP %d %s，期望 %d %s：%s", w.Code, envelope.Error.Code, status, code, w.Body)
	}
}

func TestPostgreSQLPlaylistM3UHTTPImportEncodingsAndOrder(t *testing.T) {
	f := newM3UHTTPFixture(t)
	first := f.track(t, 1, "专辑/第一首.flac", "第一首", 180)
	second := f.track(t, 2, "专辑/第二首.flac", "第二首", 200)
	gbk, err := simplifiedchinese.GBK.NewEncoder().String("#EXTM3U\r\nD:\\Music\\专辑\\第一首.flac\r\nD:\\Music\\专辑\\第二首.flac\r\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, filename, body, playlistName string
		tracks                             []string
	}{
		{"UTF8Linux", "Linux.m3u8", "#EXTM3U\n#PLAYLIST: 夜间电台\n/mnt/Music/专辑/第二首.FLAC\n/mnt/Music/专辑/第一首.flac\n", "夜间电台", []string{second, first}},
		{"GBKWindows", "周末精选.m3u", gbk, "周末精选", []string{first, second}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := requireM3UImported(t, f.upload(tc.filename, tc.body, uuid.New()), tc.playlistName, personal.PlaylistImportStats{Imported: 2, ByPath: 2})
			f.requireTrackOrder(t, result.Playlist.ID, tc.tracks...)
		})
	}
	f.requireCounts(t, 2, 2)
}

func TestPostgreSQLPlaylistM3UHTTPImportMatchingAndReplay(t *testing.T) {
	f := newM3UHTTPFixture(t)
	pathTrack := f.track(t, 1, "专辑/路径.flac", "路径", 100)
	nameTrack := f.track(t, 2, "专辑/唯一原版.flac", "唯一", 182)
	f.track(t, 3, "专辑/同名一.flac", "同名", 180)
	f.track(t, 4, "专辑/同名二.flac", "同名", 180)
	missing := f.track(t, 5, "专辑/缺失.flac", "缺失", 60)
	f.exec(t, `UPDATE tracks SET source_status='missing' WHERE id=$1`, missing)
	testsupport.RefreshFieldLayers(t, f.database)
	const body = "#EXTM3U\n#EXTINF:180,艺人 - 唯一\n异地/改过的文件名.flac\n专辑/路径.flac\n专辑/路径.flac\n" +
		"#EXTINF:180,艺人 - 同名\n异地/同名.flac\n#EXTINF:60,艺人 - 缺失\n专辑/缺失.flac\n"
	key := uuid.New()
	w := f.upload("混合歌单.m3u8", body, key)
	result := requireM3UImported(t, w, "混合歌单", personal.PlaylistImportStats{
		Imported: 2, ByPath: 1, ByName: 1, Duplicates: 1, UnmatchedTotal: 2,
	}, personal.UnmatchedLine{Line: 7, Text: "异地/同名.flac"}, personal.UnmatchedLine{Line: 9, Text: "专辑/缺失.flac"})
	f.requireTrackOrder(t, result.Playlist.ID, nameTrack, pathTrack)
	replayed := f.upload("混合歌单.m3u8", body, key)
	if replayed.Code != w.Code || !bytes.Equal(replayed.Body.Bytes(), w.Body.Bytes()) {
		t.Fatalf("重放 HTTP %d %s，首响应 HTTP %d %s", replayed.Code, replayed.Body, w.Code, w.Body)
	}
	requireM3UError(t, f.upload("混合歌单.m3u8", body+"专辑/路径.flac\n", key), http.StatusConflict, "idempotency_conflict")
	f.requireCounts(t, 1, 1)
}

func TestPostgreSQLPlaylistM3UHTTPImportValidation(t *testing.T) {
	f := newM3UHTTPFixture(t)
	f.track(t, 1, "专辑/已知.flac", "已知", 180)
	for _, tc := range []struct {
		name, filename, body, code string
		status                     int
	}{
		{"NoMatch", "全未命中.m3u8", "#EXTM3U\n专辑/不存在.flac\n", "playlist_import_empty", http.StatusUnprocessableEntity},
		{"FileTooLarge", "超大.m3u", strings.Repeat("x", personal.MaxPlaylistFileBytes+1), "playlist_file_too_large", http.StatusRequestEntityTooLarge},
		{"MissingFilename", "", "专辑/已知.flac\n", "invalid_input", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireM3UError(t, f.upload(tc.filename, tc.body, uuid.New()), tc.status, tc.code)
			f.requireCounts(t, 0, 0)
		})
	}
}

func TestPostgreSQLPlaylistM3UHTTPExportRoundTrip(t *testing.T) {
	f := newM3UHTTPFixture(t)
	physical := f.track(t, 1, "专辑/实轨.flac", "实轨", 180)
	cueFirst := f.track(t, 2, "组曲/发行.cue#track-1@整轨.flac#index-0", "序曲", 110)
	cueSecond := f.track(t, 3, "组曲/发行.cue#track-2@整轨.flac#index-8250", "终曲", 120)
	f.exec(t, `UPDATE tracks SET source_kind='cue_virtual', cue_sheet_path='组曲/发行.cue',
		cue_parent_relative_path='组曲/整轨.flac', cue_referenced_file='整轨.flac',
		cue_index_frames=CASE WHEN id=$1 THEN 0 ELSE 8250 END,
		cue_end_frames=CASE WHEN id=$1 THEN 8250 ELSE 17250 END WHERE id IN ($1,$2)`, cueFirst, cueSecond)
	testsupport.RefreshFieldLayers(t, f.database)
	const name = "夜间 聆听"
	create, err := json.Marshal(map[string]any{"name": name, "track_ids": []string{cueSecond, physical, cueFirst}})
	if err != nil {
		t.Fatal(err)
	}
	w := f.request(http.MethodPost, m3uPlaylistsURL, "application/json", string(create), uuid.New(), f.token)
	if w.Code != http.StatusCreated {
		t.Fatalf("创建导出夹具 HTTP %d：%s", w.Code, w.Body)
	}
	var created personal.AddResult
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	exportURL := m3uPlaylistsURL + "/" + created.Playlist.ID + "/export"
	const wantBody = "#EXTM3U\n#EXTINF:120,艺人 - 终曲\n组曲/整轨.flac\n" +
		"#EXTINF:180,艺人 - 实轨\n专辑/实轨.flac\n#EXTINF:110,艺人 - 序曲\n组曲/整轨.flac\n"
	exported := f.request(http.MethodGet, exportURL, "", "", "", f.token)
	checkExport := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "audio/x-mpegurl; charset=utf-8" {
			t.Fatalf("导出 HTTP %d，头部 %v，内容 %s", w.Code, w.Header(), w.Body)
		}
		disposition := w.Header().Get("Content-Disposition")
		kind, params, err := mime.ParseMediaType(disposition)
		if err != nil || kind != "attachment" || !strings.Contains(disposition, "filename*=UTF-8''") || params["filename"] != name+".m3u8" {
			t.Fatalf("Content-Disposition = %q，解析为 %q %v：%v", disposition, kind, params, err)
		}
		if got := w.Body.String(); got != wantBody {
			t.Fatalf("导出内容：\n%s\n期望：\n%s", got, wantBody)
		}
	}
	t.Run("Attachment", func(t *testing.T) { checkExport(t, exported) })
	t.Run("RoundTrip", func(t *testing.T) {
		if exported.Code != http.StatusOK {
			t.Skip("导出失败，见 Attachment")
		}
		imported := requireM3UImported(t, f.upload("往返.m3u8", exported.Body.String(), uuid.New()), "往返",
			personal.PlaylistImportStats{Imported: 3, ByPath: 1, ByName: 2})
		f.requireTrackOrder(t, imported.Playlist.ID, cueSecond, physical, cueFirst)
	})
	t.Run("StillExportsMissingTrack", func(t *testing.T) {
		f.exec(t, `UPDATE tracks SET source_status='missing' WHERE id=$1`, physical)
		testsupport.RefreshFieldLayers(t, f.database)
		checkExport(t, f.request(http.MethodGet, exportURL, "", "", "", f.token))
	})
	t.Run("PrivateToOwner", func(t *testing.T) {
		_, other := f.user(t, "m3u-other")
		requireM3UError(t, f.request(http.MethodGet, exportURL, "", "", "", other), http.StatusNotFound, "not_found")
	})
}
