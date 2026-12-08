package app

import (
	"bytes"
	"image"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/library"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/zones"
)

const libraryRootsAPI = "/api/v1/library-roots"

type rootRemovalFixture struct {
	t     *testing.T
	app   *integrationTestApplication
	admin integrationTestUser
}

func newRootRemovalFixture(t *testing.T) rootRemovalFixture {
	t.Helper()
	app := newIntegrationTestApplication(t, withPausedScanTimers)
	return rootRemovalFixture{t: t, app: app, admin: app.createUser(t, "admin")}
}

func (f rootRemovalFixture) call(method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.app.request(f.t, method, path, body, &f.admin, headers)
}

func (f rootRemovalFixture) addRoot(name string) (path, id string) {
	f.t.Helper()
	path = createLibraryDirectory(f.t, f.app, name)
	return path, createRoot(f.t, f.app, f.admin, path, "create-"+name)
}

func (f rootRemovalFixture) disable(id string) {
	f.t.Helper()
	res := f.call(http.MethodPatch, libraryRootsAPI+"/"+id, map[string]any{"status": "disabled", "expected_revision": 1}, idempotencyHeader("disable-"+id))
	if res.Code != http.StatusOK {
		f.t.Fatalf("停用目录返回 HTTP %d：%s", res.Code, res.Body.String())
	}
	assertRootState(f.t, f.app.database, id, "disabled", 2)
}

func (f rootRemovalFixture) remove(id string, revision int, key string) *httptest.ResponseRecorder {
	f.t.Helper()
	return f.call(http.MethodDelete, libraryRootsAPI+"/"+id, map[string]int{"expected_revision": revision}, idempotencyHeader(key))
}

func (f rootRemovalFixture) removeDisabled(id string) {
	f.t.Helper()
	res := f.remove(id, 2, "remove-"+id)
	if res.Code != http.StatusOK {
		f.t.Fatalf("移除目录返回 HTTP %d：%s", res.Code, res.Body.String())
	}
}

type rootRemovalRelease struct {
	release, group, track string
}

func (f rootRemovalFixture) addRelease(root, title, group string) rootRemovalRelease {
	f.t.Helper()
	track := uuid.New()
	release, group := insertGroupedRelease(f.t, f.app, root, groupedRelease{
		groupID: group, title: title, artist: "合成艺人", tracks: []string{"present"}, trackIDs: []string{track},
	})
	return rootRemovalRelease{release: release, group: group, track: track}
}

func TestPostgreSQLRootRemovalStatusAndIdempotency(t *testing.T) {
	f := newRootRemovalFixture(t)
	rootPath, root := f.addRoot("library-a")
	_, otherRoot := f.addRoot("library-b")
	album := f.addRelease(root, "目录 A 专辑", "")

	requireAPIError(t, f.remove(root, 1, "active"), http.StatusConflict, "revision_conflict")
	assertRootState(t, f.app.database, root, "active", 1)
	assertOperationCount(t, f.app.database, root, 1)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM tracks WHERE id=$1 AND source_root_id=$2", album.track, root)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM releases WHERE id=$1 AND source_root_id=$2", album.release, root)

	f.disable(root)
	f.disable(otherRoot)
	requireAPIError(t, f.remove(root, 1, "stale"), http.StatusConflict, "revision_conflict")
	requireAPIError(t, f.remove(uuid.New(), 2, "unknown"), http.StatusNotFound, "not_found")
	deleteURL := libraryRootsAPI + "/" + root
	body := map[string]int{"expected_revision": 2}
	requireAPIError(t, f.call(http.MethodDelete, deleteURL, body, nil), http.StatusBadRequest, "invalid_input")
	member := f.app.createUser(t, "user")
	requireAPIError(t, f.app.request(t, http.MethodDelete, deleteURL, body, &member, idempotencyHeader("member")), http.StatusForbidden, "forbidden")
	assertOperationCount(t, f.app.database, root, 2)

	var before struct {
		Items []struct{ ID string } `json:"items"`
	}
	getJSON(t, f.app, &f.admin, libraryRootsAPI, &before)
	if len(before.Items) != 2 {
		t.Fatalf("移除前应有两个目录，实际为 %+v", before.Items)
	}

	first := f.remove(root, 2, "remove-a")
	if first.Code != http.StatusOK {
		t.Fatalf("移除目录返回 HTTP %d：%s", first.Code, first.Body.String())
	}
	want := map[string]any{"id": root, "path": filepath.Base(rootPath), "status": "removed", "revision": float64(2)}
	if got := decodeJSONMap(t, first); !reflect.DeepEqual(got, want) {
		t.Fatalf("移除响应 = %+v，期望 %+v", got, want)
	}
	replay := f.remove(root, 2, "remove-a")
	if replay.Code != http.StatusOK || !jsonResponsesEqual(t, replay, first) {
		t.Fatalf("重放移除返回 HTTP %d：%s", replay.Code, replay.Body.String())
	}
	requireAPIError(t, f.remove(otherRoot, 2, "remove-a"), http.StatusConflict, "idempotency_conflict")
	requireAPIError(t, f.remove(root, 2, "remove-a-again"), http.StatusNotFound, "not_found")
	b3RequireCount(t, f.app, 1, `SELECT count(*) FROM library_root_operations
		WHERE actor_id=$1 AND operation_type='remove' AND idempotency_key='remove-a' AND root_id IS NULL`, f.admin.id)

	var after struct {
		Items []struct{ ID string } `json:"items"`
	}
	getJSON(t, f.app, &f.admin, libraryRootsAPI, &after)
	if len(after.Items) != 1 || after.Items[0].ID != otherRoot {
		t.Fatalf("移除后列表应只含 %s，实际为 %+v", otherRoot, after.Items)
	}
}

func TestPostgreSQLRootRemovalWhileScanLocked(t *testing.T) {
	f := newRootRemovalFixture(t)
	_, root := f.addRoot("scan-locked")
	album := f.addRelease(root, "扫描锁专辑", "")
	f.disable(root)

	conn, err := f.app.database.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	tx, err := conn.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if locked, err := library.TryLockScanCoordination(t.Context(), tx); err != nil || !locked {
		t.Fatalf("取得扫描协调锁 = %v，错误 %v", locked, err)
	}

	requireAPIError(t, f.remove(root, 2, "scan-locked-remove"), http.StatusConflict, "scan_running")
	assertRootState(t, f.app.database, root, "disabled", 2)
	assertOperationCount(t, f.app.database, root, 2)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM tracks WHERE id=$1 AND source_root_id=$2", album.track, root)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM releases WHERE id=$1 AND source_root_id=$2", album.release, root)
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM library_root_operations WHERE actor_id=$1 AND idempotency_key=$2", f.admin.id, "scan-locked-remove")

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if res := f.remove(root, 2, "scan-locked-remove"); res.Code != http.StatusOK {
		t.Fatalf("释放锁后重试返回 HTTP %d：%s", res.Code, res.Body.String())
	}
}

func TestPostgreSQLRootRemovalOperationHistory(t *testing.T) {
	f := newRootRemovalFixture(t)
	path, root := f.addRoot("removed-history")
	_, other := f.addRoot("retained-history")
	f.disable(root)
	operationsAPI := "/api/v1/library-root-operations"
	read := func() []map[string]any {
		t.Helper()
		res := f.call(http.MethodGet, operationsAPI, nil, nil)
		if res.Code != http.StatusOK {
			t.Fatalf("读取目录操作返回 HTTP %d：%s", res.Code, res.Body.String())
		}
		if strings.Contains(res.Body.String(), f.app.allowedRoot) {
			t.Fatalf("操作记录披露了绝对路径：%s", res.Body.String())
		}
		body := decodeJSONMap(t, res)
		items := body["items"].([]any)
		result := make([]map[string]any, 0, len(items))
		for _, item := range items {
			result = append(result, item.(map[string]any))
		}
		return result
	}
	previous := map[string]string{}
	for _, item := range read() {
		if item["root_id"] == root {
			previous[item["id"].(string)] = item["operation"].(string)
		}
	}
	if len(previous) != 2 {
		t.Fatalf("移除前的目录记录 = %v", previous)
	}

	f.removeDisabled(root)
	var removed int
	var retained int
	for _, item := range read() {
		id := item["id"].(string)
		if operation, ok := previous[id]; ok || item["operation"] == "remove" {
			if item["operation"] == "remove" {
				removed++
			} else if item["operation"] != operation {
				t.Errorf("历史操作类型变化：%+v，期望 %s", item, operation)
			}
			delete(previous, id)
			if _, hasID := item["root_id"]; hasID || item["root_name"] != filepath.Base(path) {
				t.Errorf("已移除目录的操作记录 = %+v", item)
			}
		}
		if item["root_id"] == other {
			retained++
		}
	}
	if removed != 1 || retained != 1 || len(previous) != 0 {
		t.Fatalf("移除记录 %d 条，其他目录记录 %d 条，缺少此前的记录 %v", removed, retained, previous)
	}
}

func (f rootRemovalFixture) correctTitle(resourcePath string) string {
	f.t.Helper()
	body := map[string]any{"expected_revision": 1, "changes": map[string]any{
		"title": map[string]string{"mode": "set", "value": "人工修正标题"},
	}}
	res := f.call(http.MethodPatch, resourcePath+"/corrections", body, idempotencyHeader(uuid.New()))
	if res.Code != http.StatusOK {
		f.t.Fatalf("修正标题返回 HTTP %d：%s", res.Code, res.Body.String())
	}
	return decodeJSONMap(f.t, res)["operation_id"].(string)
}

func TestPostgreSQLRootRemovalCatalogReferences(t *testing.T) {
	f := newRootRemovalFixture(t)
	_, rootA := f.addRoot("library-a")
	_, rootB := f.addRoot("library-b")
	a := f.addRelease(rootA, "目录 A 专辑", "")
	b := f.addRelease(rootB, "目录 B 专辑", "")

	user := f.app.createUser(t, "user")
	playlist, device, zone := uuid.New(), uuid.New(), uuid.New()
	artist, artistKey := uuid.New(), uuid.New()
	mustExec(t, f.app, "INSERT INTO personal_favorite_state(user_id,revision) VALUES($1,5)", user.id)
	mustExec(t, f.app, "INSERT INTO personal_playlists(id,user_id,name,revision,track_count) VALUES($1,$2,'合成歌单',8,2)", playlist, user.id)
	mustExec(t, f.app, "INSERT INTO playback_devices(id,user_id,name) VALUES($1,$2,'合成设备')", device, user.id)
	mustExec(t, f.app, "INSERT INTO playback_zones(id,user_id,device_id,queue_revision) VALUES($1,$2,$3,3)", zone, user.id, device)
	mustExec(t, f.app, "INSERT INTO artists(id,initial_name) VALUES($1,'人工指派艺人')", artist)
	mustExec(t, f.app, `INSERT INTO artist_name_keys(id,normalization_version,normalized_key,key_hash,initial_artist_id)
		VALUES($1,1,'合成艺人',sha256(convert_to('合成艺人','UTF8')),$2)`, artistKey, artist)

	// B 放在队列首位，移除 A 后 B 的持久队列条目也可逐字段比较。
	for position, album := range []rootRemovalRelease{b, a} {
		releaseOperation := f.correctTitle("/api/v1/releases/" + album.release)
		trackOperation := f.correctTitle("/api/v1/tracks/" + album.track)
		mustExec(t, f.app, "INSERT INTO favorite_tracks(user_id,track_id) VALUES($1,$2)", user.id, album.track)
		mustExec(t, f.app, "INSERT INTO favorite_albums(user_id,group_id) VALUES($1,$2)", user.id, album.group)
		mustExec(t, f.app, "INSERT INTO rating_tracks(user_id,track_id,rating) VALUES($1,$2,4)", user.id, album.track)
		mustExec(t, f.app, "INSERT INTO rating_albums(user_id,group_id,rating) VALUES($1,$2,5)", user.id, album.group)
		mustExec(t, f.app, "INSERT INTO play_history(user_id,track_id,idempotency_key,played_seconds,started_at) VALUES($1,$2,$3,65,now()-interval '65 seconds')", user.id, album.track, uuid.New())
		mustExec(t, f.app, `INSERT INTO personal_playlist_items(id,user_id,playlist_id,track_id,order_key)
			VALUES(gen_random_uuid(),$1,$2,$3,$4)`, user.id, playlist, album.track, position+1)
		mustExec(t, f.app, `INSERT INTO personal_playlist_undo(user_id,playlist_id,token,item_id,track_id,order_key,added_at,original_position,removal_revision)
			VALUES($1,$2,gen_random_uuid(),gen_random_uuid(),$3,$4,now(),$4,7)`, user.id, playlist, album.track, position+1)
		mustExec(t, f.app, "INSERT INTO playback_queue_entries(zone_id,entry_id,position,track_id) VALUES($1,gen_random_uuid(),$2,$3)", zone, position, album.track)
		mustExec(t, f.app, `INSERT INTO artist_assignment_overrides(track_id,release_id,key_id,artist_id,operation_id)
			VALUES($1,NULL,$3,$4,$5),(NULL,$2,$3,$4,$6)`, album.track, album.release, artistKey, artist, trackOperation, releaseOperation)
		mustExec(t, f.app, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
			VALUES('lyrics',$1,1,'synthetic','done'),('release',$2,1,'synthetic','done')`, album.track, album.release)
		mustExec(t, f.app, `INSERT INTO external_links(id,source,object_type,object_id,external_id,method,confidence)
			VALUES(gen_random_uuid(),'musicbrainz','track',$1,$1::uuid::text,'manual','high'),
			      (gen_random_uuid(),'musicbrainz','release',$2,$2::uuid::text,'manual','high')`, album.track, album.release)
	}

	// 这一条撤销记录的目标是 B 曲目，但恢复位置引用了 A 曲目。
	crossUndo := uuid.New()
	mustExec(t, f.app, `INSERT INTO personal_playlist_undo(user_id,playlist_id,token,item_id,track_id,order_key,added_at,original_position,previous_track_id,removal_revision)
		VALUES($1,$2,$3,gen_random_uuid(),$4,2,now(),2,$5,7)`, user.id, playlist, crossUndo, b.track, a.track)
	track := func(album rootRemovalRelease) []any { return []any{album.track} }
	release := func(album rootRemovalRelease) []any { return []any{album.release} }
	group := func(album rootRemovalRelease) []any { return []any{album.group} }
	trackAndRelease := func(album rootRemovalRelease) []any { return []any{album.track, album.release} }
	references := []struct {
		table, predicate string
		targets          func(rootRemovalRelease) []any
		want             int
	}{
		{"tracks", "id=$1", track, 1},
		{"releases", "id=$1", release, 1},
		{"release_groups", "id=$1", group, 1},
		{"favorite_tracks", "track_id=$1", track, 1},
		{"favorite_albums", "group_id=$1", group, 1},
		{"rating_tracks", "track_id=$1", track, 1},
		{"rating_albums", "group_id=$1", group, 1},
		{"play_history", "track_id=$1", track, 1},
		{"personal_playlist_items", "track_id=$1", track, 1},
		{"personal_playlist_undo", "track_id=$1 AND previous_track_id IS NULL", track, 1},
		{"playback_queue_entries", "track_id=$1", track, 1},
		{"track_corrections", "track_id=$1", track, 1},
		{"release_corrections", "release_id=$1", release, 1},
		{"artist_assignment_overrides", "track_id=$1 OR release_id=$2", trackAndRelease, 2},
		{"curation_work_states", "target_id IN ($1,$2)", trackAndRelease, 2},
		{"external_links", "object_id IN ($1,$2)", trackAndRelease, 2},
	}
	preserved := make(map[string]string, len(references))
	snapshot := func(table, predicate string, args []any) string {
		t.Helper()
		query := "SELECT coalesce(jsonb_agg(to_jsonb(r) ORDER BY to_jsonb(r)), '[]')::text FROM " + table + " r WHERE " + predicate
		var rows string
		if err := f.app.database.QueryRowContext(t.Context(), query, args...).Scan(&rows); err != nil {
			t.Fatalf("读取 %s 的快照：%v", table, err)
		}
		return rows
	}
	for _, reference := range references {
		query := "SELECT count(*) FROM " + reference.table + " WHERE " + reference.predicate
		b3RequireCount(t, f.app, reference.want, query, reference.targets(a)...)
		b3RequireCount(t, f.app, reference.want, query, reference.targets(b)...)
		preserved[reference.table] = snapshot(reference.table, reference.predicate, reference.targets(b))
	}

	f.disable(rootA)
	f.removeDisabled(rootA)

	assertRootState(t, f.app.database, rootB, "active", 1)
	for _, reference := range references {
		if rows := snapshot(reference.table, reference.predicate, reference.targets(a)); rows != "[]" {
			t.Errorf("%s 仍含 A 的数据：%s", reference.table, rows)
		}
		if rows := snapshot(reference.table, reference.predicate, reference.targets(b)); rows != preserved[reference.table] {
			t.Errorf("%s 中 B 的数据变化：移除前 %s，移除后 %s", reference.table, preserved[reference.table], rows)
		}
	}
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM personal_playlist_undo WHERE token=$1 OR previous_track_id=$2", crossUndo, a.track)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM personal_playlists WHERE id=$1 AND track_count=1 AND revision=9", playlist)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM personal_favorite_state WHERE user_id=$1 AND revision=6", user.id)
}

func TestPostgreSQLRootRemovalReleaseGroups(t *testing.T) {
	f := newRootRemovalFixture(t)
	_, rootA := f.addRoot("library-a")
	_, rootB := f.addRoot("library-b")
	a := f.addRelease(rootA, "共享专辑 A 版", "")
	b := f.addRelease(rootB, "共享专辑 B 版", a.group)
	orphan := f.addRelease(rootA, "只有 A 版的专辑", "")
	user := f.app.createUser(t, "user")
	for _, groupID := range []string{a.group, orphan.group} {
		mustExec(t, f.app, "INSERT INTO favorite_albums(user_id,group_id) VALUES($1,$2)", user.id, groupID)
		mustExec(t, f.app, "INSERT INTO rating_albums(user_id,group_id,rating) VALUES($1,$2,5)", user.id, groupID)
	}
	mustExec(t, f.app, "UPDATE release_groups SET default_release_id=$1 WHERE id=$2", a.release, a.group)
	groupURL := "/api/v1/release-groups/" + a.group
	var before catalog.ReleaseGroupDetail
	getJSON(t, f.app, &f.admin, groupURL, &before)
	if len(before.Releases) != 2 || before.DefaultReleaseID == nil || *before.DefaultReleaseID != a.release {
		t.Fatalf("移除前的共享专辑组 = %+v", before)
	}

	f.disable(rootA)
	f.removeDisabled(rootA)

	var after catalog.ReleaseGroupDetail
	getJSON(t, f.app, &f.admin, groupURL, &after)
	if after.ReleaseCount != 1 || len(after.Releases) != 1 || after.Releases[0].ID != b.release || after.DefaultReleaseID != nil {
		t.Errorf("移除后的共享专辑组应只含 B 版且未设默认版本，实际为 %+v", after)
	}
	requireAPIError(t, f.call(http.MethodGet, "/api/v1/release-groups/"+orphan.group, nil, nil), http.StatusNotFound, "not_found")
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM release_groups WHERE id=$1", orphan.group)
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM releases WHERE id=$1 OR id=$2", a.release, orphan.release)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM favorite_albums WHERE user_id=$1 AND group_id=$2", user.id, a.group)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM rating_albums WHERE user_id=$1 AND group_id=$2 AND rating=5", user.id, a.group)
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM favorite_albums WHERE group_id=$1", orphan.group)
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM rating_albums WHERE group_id=$1", orphan.group)
}

func TestPostgreSQLRootRemovalCrossRootMerge(t *testing.T) {
	for _, removedSide := range []string{"source", "target"} {
		t.Run(removedSide, func(t *testing.T) {
			f := newRootRemovalFixture(t)
			_, rootA := f.addRoot("library-a")
			_, rootB := f.addRoot("library-b")
			a := f.addRelease(rootA, "目录 A 专辑", "")
			b := f.addRelease(rootB, "目录 B 专辑", "")
			source, target := a, b
			if removedSide == "target" {
				source, target = b, a
			}
			targetURL := "/api/v1/releases/" + target.release
			sourceURL := "/api/v1/releases/" + source.release
			var preview map[string]any
			getJSON(t, f.app, &f.admin, targetURL+"/merge-preview?source="+source.release, &preview)
			body := map[string]any{"source_release_id": source.release, "token": preview["token"]}
			res := f.call(http.MethodPost, targetURL+"/merge", body, idempotencyHeader(uuid.New()))
			if res.Code != http.StatusOK {
				t.Fatalf("合并发行返回 HTTP %d：%s", res.Code, res.Body.String())
			}
			var operation string
			if err := f.app.database.QueryRowContext(t.Context(), "SELECT operation_id FROM release_merges WHERE source_release_id=$1 AND target_release_id=$2", source.release, target.release).Scan(&operation); err != nil {
				t.Fatalf("读取合并操作：%v", err)
			}
			requireAPIError(t, f.call(http.MethodGet, sourceURL, nil, nil), http.StatusNotFound, "not_found")

			f.disable(rootA)
			f.removeDisabled(rootA)

			b3RequireCount(t, f.app, 0, "SELECT count(*) FROM release_merges WHERE source_release_id=$1 OR target_release_id=$1", a.release)
			b3RequireCount(t, f.app, 2, "SELECT count(*) FROM operations_release_targets WHERE operation_id=$1 AND release_id IN ($2,$3)", operation, a.release, b.release)
			b3RequireCount(t, f.app, 1, `SELECT count(*) FROM media m JOIN tracks t ON t.medium_id=m.id
				WHERE t.id=$1 AND m.release_id=$2 AND m.position=1 AND m.origin_release_id IS NULL`, b.track, b.release)
			var survivor catalog.ReleaseDetail
			getJSON(t, f.app, &f.admin, "/api/v1/releases/"+b.release, &survivor)
			if survivor.ID != b.release || survivor.TrackCount != 1 {
				t.Fatalf("幸存发行应独立且只含 B 曲目，实际为 %+v", survivor)
			}
			requireAPIError(t, f.call(http.MethodGet, "/api/v1/releases/"+a.release, nil, nil), http.StatusNotFound, "not_found")
		})
	}
}

func TestPostgreSQLRootRemovalGovernanceRevert(t *testing.T) {
	var logs lockedBuffer
	app := newIntegrationTestApplicationWithLogger(t, slog.New(slog.NewTextHandler(&logs, nil)), withPausedScanTimers)
	f := rootRemovalFixture{t: t, app: app, admin: app.createUser(t, "admin")}
	_, root := f.addRoot("revert-target")
	album := f.addRelease(root, "治理操作专辑", "")
	operation := f.correctTitle("/api/v1/releases/" + album.release)

	f.disable(root)
	f.removeDisabled(root)

	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM operations WHERE id=$1 AND target_id=$2 AND operation_type='release_correction'", operation, album.release)
	res := f.call(http.MethodPost, revertPath(operation), nil, idempotencyHeader(uuid.New()))
	if res.Code >= http.StatusInternalServerError {
		t.Logf("撤销已移除对象时的服务端日志：\n%s", logs.String())
	}
	requireAPIError(t, res, http.StatusNotFound, "not_found")
}

func TestPostgreSQLRootRemovalArtworkAndMusicFiles(t *testing.T) {
	f := newRootRemovalFixture(t)
	pathA, rootA := f.addRoot("library-a")
	pathB, rootB := f.addRoot("library-b")
	exclusive := f.addRelease(rootA, "独占封面专辑", "")
	sharedA := f.addRelease(rootA, "共享封面 A 专辑", "")
	sharedB := f.addRelease(rootB, "共享封面 B 专辑", "")

	// 同一个受管缓存键绑定两个发行，独占封面则只绑定到 A。
	store := artwork.NewStore(f.app.dataDirectory)
	bind := func(width int, albums ...rootRemovalRelease) (string, []byte) {
		t.Helper()
		var imageBytes bytes.Buffer
		if err := png.Encode(&imageBytes, image.NewNRGBA(image.Rect(0, 0, width, 2))); err != nil {
			t.Fatal(err)
		}
		data := imageBytes.Bytes()
		stored, err := store.Describe(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, album := range albums {
			if err := testsupport.BindArtwork(t.Context(), f.app.database, store, album.release, data, "embedded"); err != nil {
				t.Fatalf("绑定封面：%v", err)
			}
		}
		path := filepath.Join(f.app.dataDirectory, "artwork", stored.Key)
		requireUploadBytes(t, path, data)
		return path, data
	}
	exclusiveCache, cover := bind(3, exclusive)
	sharedCache, sharedCover := bind(4, sharedA, sharedB)

	musicFiles := map[string][]byte{}
	for _, item := range []struct {
		path string
		root rootRemovalRelease
	}{
		{pathA, exclusive}, {pathA, sharedA}, {pathB, sharedB},
	} {
		dir := filepath.Join(item.path, item.root.release)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, data := range map[string][]byte{
			"0.flac": uploadTestAudio(t, 7, "合成曲目"), "cover.png": cover,
			"0.lrc": []byte("[00:00.00]合成歌词"), "booklet.txt": []byte("合成附件"),
		} {
			path := filepath.Join(dir, name)
			writeUploadTestFile(t, path, data)
			musicFiles[path] = data
		}
	}

	f.disable(rootA)
	f.removeDisabled(rootA)

	requireUploadAbsent(t, exclusiveCache)
	requireUploadBytes(t, sharedCache, sharedCover)
	b3RequireCount(t, f.app, 1, "SELECT count(*) FROM release_artworks WHERE release_id=$1 AND storage_key=$2", sharedB.release, filepath.Base(sharedCache))
	for path, data := range musicFiles {
		requireUploadBytes(t, path, data)
	}
}

func TestPostgreSQLRootRemovalRescanSamePath(t *testing.T) {
	f := newRootRemovalFixture(t)
	path, firstRoot := f.addRoot("rescanned-library")
	writeSyntheticTrack(t, filepath.Join(path, "album", "track.flac"), 17,
		"TITLE=合成曲目", "ALBUM=合成专辑", "ARTIST=合成艺人", "TRACKNUMBER=1")

	scanTrack := func(root string) string {
		t.Helper()
		runScan(t, f.app, &f.admin)
		var track string
		if err := f.app.database.QueryRowContext(t.Context(), `SELECT id FROM tracks
			WHERE source_root_id=$1 AND relative_path='album/track.flac' AND source_status='present'`, root).Scan(&track); err != nil {
			t.Fatalf("读取扫描入库曲目：%v", err)
		}
		b3RequireCount(t, f.app, 1, "SELECT count(*) FROM tracks WHERE source_root_id=$1", root)
		return track
	}
	firstTrack := scanTrack(firstRoot)
	f.disable(firstRoot)
	f.removeDisabled(firstRoot)
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM tracks WHERE id=$1", firstTrack)

	secondRoot := createRoot(t, f.app, f.admin, path, "create-rescanned-again")
	secondTrack := scanTrack(secondRoot)
	if secondRoot == firstRoot || secondTrack == firstTrack {
		t.Fatalf("重新登记并扫描应生成新 ID，目录 %s → %s，曲目 %s → %s", firstRoot, secondRoot, firstTrack, secondTrack)
	}
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM tracks WHERE id=$1", firstTrack)
}

func TestPostgreSQLRootRemovalLoadedPlaybackQueue(t *testing.T) {
	f := newRootRemovalFixture(t)
	_, rootA := f.addRoot("library-a")
	_, rootB := f.addRoot("library-b")
	a := f.addRelease(rootA, "目录 A 专辑", "")
	bFirst := f.addRelease(rootB, "目录 B 首曲", "")
	bNext := f.addRelease(rootB, "目录 B 后继", "")
	member := f.app.createUser(t, "user")

	call := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		return f.app.request(t, method, zonesSamplePrefix+path, body, &member, nil)
	}
	device := zonesSampleDecode[zones.RegisterDeviceResult](t, call(http.MethodPost, "/devices", map[string]any{
		"name": "测试播放区", "kind": "browser", "volume": 0.5, "muted": false, "settings": map[string]any{},
	}), http.StatusCreated)
	zonePath := "/zones/" + device.Zone.ZoneID
	command := func(body map[string]any) zones.CommandResult {
		t.Helper()
		return zonesSampleDecode[zones.CommandResult](t, call(http.MethodPost, zonePath+"/commands", body), http.StatusOK)
	}
	loadQueue := func() zones.QueueResult {
		t.Helper()
		return zonesSampleDecode[zones.QueueResult](t, call(http.MethodGet, zonePath+"/queue", nil), http.StatusOK)
	}
	current := command(map[string]any{
		"command": "import", "mode": "sequential", "current_entry_id": "a-current", "position_seconds": 3, "history": []string{"b-first"},
		"entries": []map[string]string{
			{"entry_id": "b-first", "track_id": bFirst.track},
			{"entry_id": "a-current", "track_id": a.track},
			{"entry_id": "a-next", "track_id": a.track},
			{"entry_id": "b-next", "track_id": bNext.track},
		},
	}).Zone
	before := loadQueue()
	if len(before.Entries) != 4 || current.Current == nil || current.Current.EntryID != before.Entries[1].EntryID ||
		current.Current.Track.TrackID != a.track || current.Position.Seconds != 3 {
		t.Fatalf("移除前当前项 = %+v，队列 = %+v", current.Current, before)
	}

	f.disable(rootA)
	f.removeDisabled(rootA)

	after := loadQueue()
	if after.QueueRevision <= before.QueueRevision || len(after.Entries) != 2 ||
		after.Entries[0].EntryID != before.Entries[0].EntryID || after.Entries[1].EntryID != before.Entries[3].EntryID ||
		after.Entries[0].Track.TrackID != bFirst.track || after.Entries[1].Track.TrackID != bNext.track {
		t.Fatalf("移除后队列应依序保留 B 的两条记录并增加版本，当前为 %+v，原版本为 %d", after, before.QueueRevision)
	}
	snapshot := zonesSampleDecode[zones.Snapshot](t, call(http.MethodGet, "", nil), http.StatusOK)
	if len(snapshot.Zones) != 1 {
		t.Fatalf("移除后的播放区 = %+v", snapshot.Zones)
	}
	state := snapshot.Zones[0]
	if state.Current == nil || state.Current.EntryID != before.Entries[3].EntryID || state.Position.Seconds != 0 ||
		state.Status != "paused" || state.QueueRevision != after.QueueRevision {
		t.Fatalf("移除后应在后继条目开头暂停，实际为 %+v", state)
	}
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM playback_queue_entries WHERE track_id=$1", a.track)
	b3RequireCount(t, f.app, 1, `SELECT count(*) FROM playback_zones
		WHERE id=$1 AND current_entry_id=$2 AND queue_revision=$3 AND position_seconds=0`, device.Zone.ZoneID, state.Current.EntryID, after.QueueRevision)

	enqueued := command(map[string]any{"command": "enqueue", "track_ids": []string{bFirst.track}})
	final := loadQueue()
	if final.QueueRevision <= after.QueueRevision || final.QueueRevision != enqueued.Zone.QueueRevision ||
		len(final.Entries) != 3 || final.Entries[2].Track.TrackID != bFirst.track {
		t.Fatalf("移除后向已加载的队列追加 B 曲目，得到 %+v", final)
	}
	b3RequireCount(t, f.app, 0, "SELECT count(*) FROM playback_queue_entries WHERE track_id=$1", a.track)
}
