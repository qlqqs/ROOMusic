package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

func TestPostgreSQLPluginIdentificationWaitsForMusicBrainz(t *testing.T) {
	for _, mbStatus := range []string{"matched", "unmatched", "disabled"} {
		t.Run(mbStatus, func(t *testing.T) {
			builtin, err := upstreammock.New(upstreammock.Options{})
			requireCurationOK(t, err)
			entered, proceed := make(chan struct{}), make(chan struct{})
			var firstRequest, releaseRequest sync.Once
			resume := func() { releaseRequest.Do(func() { close(proceed) }) }
			defer resume()
			mock := &identificationUpstream{
				builtin: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasPrefix(r.URL.Path, "/musicbrainz/") {
						firstRequest.Do(func() {
							close(entered)
							select {
							case <-proceed:
							case <-r.Context().Done():
							}
						})
					}
					builtin.ServeHTTP(w, r)
				}),
				pageSize: len(identSongs), matchMusicBrainz: mbStatus == "matched",
			}
			f := newPluginProgramFixture(t, mock)
			f.mock = mock
			f.addPlugin(t, identFirst, "1.0.0")
			app := f.integrationTestApplication
			var id string
			if mbStatus == "matched" {
				id = seedFileIDRelease(t, f, fileIDMBAlbum, fileIDMBArtist, "", fileIDMBTracks, true)
			} else {
				id, _ = f.release(t, identTitle, false)
			}
			var statusAtSearch, yearAtSearch string
			var searchErr error
			mock.mu.Lock()
			mock.observeNameSearch = func(r *http.Request) {
				searchErr = app.database.QueryRowContext(r.Context(), `SELECT coalesce((SELECT status FROM curation_release_match_results WHERE release_id=$1 AND source='musicbrainz'),''),
					coalesce(year::text,'') FROM release_effective WHERE id=$1`, id).Scan(&statusAtSearch, &yearAtSearch)
			}
			mock.mu.Unlock()

			if mbStatus == "disabled" {
				f.run(t)
				select {
				case <-entered:
					t.Fatal("停用的 MB 收到了请求")
				default:
				}
			} else {
				f.enable(t, "musicbrainz", true)
				f.clock.tick <- time.Unix(0, f.clock.now.Add(int64(7*time.Hour)))
				select {
				case <-entered:
				case <-time.After(10 * time.Second):
					t.Fatal("MB 没有开始处理新发行")
				}
				var progress curation.Progress
				getJSON(t, app, &f.admin, curationBase+"/progress", &progress)
				i := slices.IndexFunc(progress.Queues[:], func(q curation.QueueProgress) bool { return q.ID == "plugin_release" })
				if i < 0 || progress.Queues[i].Remaining != 1 || progress.Queues[i].Ready != 0 {
					t.Fatalf("MB 处理期间应有一项插件工作等待领取，队列 %+v", progress.Queues)
				}
				f.wantCalls(t)
				resume()
				f.clock.wait(t)
				f.result(t, id, "musicbrainz", mbStatus)
			}

			f.result(t, id, identFirst, "unmatched")
			mock.mu.Lock()
			gotStatus, gotYear, err := statusAtSearch, yearAtSearch, searchErr
			mock.mu.Unlock()
			requireCurationOK(t, err)
			wantStatus, wantYear := mbStatus, ""
			if mbStatus == "matched" {
				wantYear = "2021"
			} else if mbStatus == "disabled" {
				wantStatus = ""
			}
			if gotStatus != wantStatus || gotYear != wantYear {
				t.Fatalf("插件发出名字查询时 MB 结论为 %q、展示年份为 %q，期望 %q 和 %q", gotStatus, gotYear, wantStatus, wantYear)
			}
			f.wantCalls(t, identFirst+"/by-name")
			before := b3WorkState(t, app, "plugin_release", id)
			f.run(t)
			f.wantCalls(t, identFirst+"/by-name")
			if after := b3WorkState(t, app, "plugin_release", id); after.Generation != before.Generation || !after.UpdatedAt.Equal(before.UpdatedAt) {
				t.Fatalf("再次盘点重新排队了插件工作：之前 %+v，之后 %+v", before, after)
			}
		})
	}
}

func TestPostgreSQLPluginIdentificationRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, title, route string
		single             bool
		calls              []string
	}{
		{"album", identTitle, "album", false, []string{"by-name", "tracks"}},
		{"reverse", "未知专辑", "reverse", false, []string{"search", "search", "tracks"}},
		{"single", "散放曲目", "single", true, []string{"search"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIdentificationFixture(t, "group-a")
			id, _ := f.release(t, tc.title, tc.single)
			if tc.route == "album" {
				f.enable(t, "musicbrainz", true)
			}
			if tc.route == "reverse" {
				mustExec(t, f.integrationTestApplication, `UPDATE tracks SET title='Track 04',artist='未知艺术家' WHERE medium_id IN(SELECT id FROM media WHERE release_id=$1) AND position=4`, id)
				refreshFixtureLayers(t, f.integrationTestApplication, id)
			}
			f.run(t)
			if tc.route == "album" {
				f.result(t, id, "musicbrainz", "unmatched")
			}
			var calls []string
			for _, path := range tc.calls {
				calls = append(calls, identFirst+"/"+path)
			}
			f.wantCalls(t, calls...)
			f.result(t, id, identFirst, "matched")
			f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release' AND target_id=$1 AND result->'plugins'->$2->>'route'=$3`, id, identFirst, tc.route)
			f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND label='原有厂牌' AND album_artist=$2`, id, identArtist)
			if tc.single {
				f.count(t, 1, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='track' AND external_id='41'`, identFirst)
				f.count(t, 0, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='release'`, identFirst)
				return
			}
			f.count(t, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title=$2 AND year=2024 AND catalog_number='SYN-24' AND barcode='0012345678905'`, id, identTitle)
			f.count(t, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2 AND field IN ('label','album_artist')`, id, identFirst)
			f.count(t, 4, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='track' AND external_id IN ('41','42','43','44')`, identFirst)
			f.count(t, 1, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2 AND field='genre' AND value @> '["Folk"]'`, id, identFirst)
			if tc.route == "reverse" {
				f.count(t, 2, `SELECT count(*) FROM track_external_values v JOIN tracks t ON t.id=v.track_id
				 JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND t.position=4 AND v.source=$2
				 AND ((v.field='title' AND v.value=to_jsonb($3::text)) OR (v.field='artist' AND v.value=to_jsonb($4::text)))`, id, identFirst, identSongs[3], identArtist)
			}
			f.count(t, 0, `SELECT count(*) FROM track_external_values v JOIN tracks t ON t.id=v.track_id
			 JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND t.position<4 AND v.source=$2`, id, identFirst)
		})
	}
}

func TestPostgreSQLPluginIdentificationOrdering(t *testing.T) {
	for _, scenario := range []string{"first", "reordered", "fallback", "retry"} {
		t.Run(scenario, func(t *testing.T) {
			f := newIdentificationFixture(t, "group-a")
			f.addPlugin(t, identSecond, "1.0.0")
			id, _ := f.release(t, identTitle, false)
			first, second := identFirst, identSecond
			order := readSourceOrder(t, f.call(t, "GET", sourceOrderAPI, nil, 200), sources.Identification)
			requireSourceOrderIDs(t, order, "musicbrainz", first, second)
			if scenario == "reordered" {
				first, second = second, first
				f.call(t, "PUT", sourceOrderAPI+"/identification", sourceOrderWrite{order.Version, []string{"musicbrainz", first, second}}, 200)
			}
			if scenario == "fallback" || scenario == "retry" {
				f.mock.status[first] = 503
			}
			if scenario == "retry" {
				f.mock.status[second] = 404
			}
			f.run(t)
			// 同一次能力调用遇到 503 时，宿主 HTTP 客户端会重发。这里只比较插件之间的先后。
			orderCalls := func(want ...string) {
				t.Helper()
				got := slices.Compact(slices.Clone(f.mock.calls))
				if !slices.Equal(got, want) {
					t.Errorf("请求顺序 %v，期望 %v", f.mock.calls, want)
				}
			}
			switch scenario {
			case "fallback":
				f.result(t, id, second, "matched")
				orderCalls(first+"/by-name", second+"/by-name", second+"/tracks")
			case "retry":
				f.count(t, 1, `SELECT count(*) FROM curation_work_states WHERE subject='plugin_release' AND target_id=$1 AND status='try_later' AND next_attempt_at IS NOT NULL AND result->'retry'->>'source'=$2`, id, first)
				f.result(t, id, second, "unmatched")
				orderCalls(first+"/by-name", second+"/by-name")
				delete(f.mock.status, first)
				f.run(t)
				f.result(t, id, first, "matched")
				orderCalls(first+"/by-name", second+"/by-name", first+"/by-name", first+"/tracks")
			default:
				f.result(t, id, first, "matched")
				f.wantCalls(t, first+"/by-name", first+"/tracks")
			}
		})
	}
}

func TestPostgreSQLPluginIdentificationVersions(t *testing.T) {
	for _, tc := range []struct{ name, group, status string }{{"same", "group-a", "matched"}, {"different", "group-b", "conflict"}, {"budget", "group-a", "conflict"}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIdentificationFixture(t, "group-a", tc.group)
			if tc.name == "budget" {
				f.mock.pageSize = 1
			}
			id, _ := f.release(t, identTitle, false)
			f.run(t)
			r := f.result(t, id, identFirst, tc.status)
			switch tc.name {
			case "same":
				if !r.VersionUncertain || r.ReleaseSummary == nil || r.ReleaseSummary.ExternalID == nil || *r.ReleaseSummary.ExternalID != "album-1" {
					t.Errorf("第一张与版本存疑标记 %+v", r)
				}
				f.count(t, 1, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='release' AND object_id=$2 AND external_id='album-1'`, identFirst, id)
				f.count(t, 0, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='track'`, identFirst)
				f.count(t, 2, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2
				 AND ((field='year' AND value='2024'::jsonb) OR (field='genre' AND value='["Folk"]'::jsonb))`, id, identFirst)
				f.count(t, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2 AND field NOT IN ('year','genre')`, id, identFirst)
			case "different":
				if !slices.Contains(r.Conflicts, "different_release_groups") {
					t.Errorf("不同组冲突 %+v", r)
				}
			case "budget":
				if !slices.Contains(r.Conflicts, "request_limit") {
					t.Errorf("达到上限的冲突 %+v", r)
				}
				want := []string{identFirst + "/by-name"}
				for range 7 {
					want = append(want, identFirst+"/tracks")
				}
				f.wantCalls(t, want...)
			}
		})
	}
}

func TestPostgreSQLPluginIdentificationPartialCoverage(t *testing.T) {
	for _, tc := range []struct {
		name              string
		unavailableTracks int
		trackPositions    []int
	}{
		{name: "consecutive", unavailableTracks: 1},
		{name: "gap", unavailableTracks: 2, trackPositions: []int{1, 2, 4, 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newIdentificationFixture(t, "group-a")
			f.mock.mu.Lock()
			f.mock.unavailableTracks = tc.unavailableTracks
			f.mock.trackPositions = tc.trackPositions
			f.mock.mu.Unlock()
			id, _ := f.release(t, identTitle, false)
			mustExec(t, f.integrationTestApplication, `UPDATE releases SET album_artist=NULL,label=NULL WHERE id=$1`, id)
			refreshFixtureLayers(t, f.integrationTestApplication, id)

			f.run(t)
			f.wantCalls(t, identFirst+"/by-name", identFirst+"/tracks")
			if r := f.result(t, id, identFirst, "matched"); !r.VersionUncertain || !slices.Contains(r.AcceptedDifferences, "partial_subset") {
				t.Errorf("应认出部分覆盖并标记版本存疑，实际 %+v", r)
			}
			f.count(t, 3, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2
			 AND ((field='year' AND value='2024'::jsonb) OR (field='genre' AND value='["Folk"]'::jsonb)
			 OR (field='album_artist' AND value=to_jsonb($3::text)))`, id, identFirst, identArtist)
			f.count(t, 0, `SELECT count(*) FROM release_external_values WHERE release_id=$1 AND source=$2 AND field NOT IN ('year','genre','album_artist')`, id, identFirst)
			f.count(t, 1, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='release' AND object_id=$2 AND external_id='album-1'`, identFirst, id)
			f.count(t, 0, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='track'`, identFirst)
			f.count(t, 0, `SELECT count(*) FROM track_external_values v JOIN tracks t ON t.id=v.track_id
			 JOIN media m ON m.id=t.medium_id WHERE m.release_id=$1 AND v.source=$2`, id, identFirst)
		})
	}
}

func TestPostgreSQLPluginIdentificationMergeAndRevert(t *testing.T) {
	f := newIdentificationFixture(t, "group-a")
	a, groupA := f.release(t, identTitle, false)
	// 两张采用不同的本地标题，避免本地同名同艺人归组本身成立。
	b, groupB := f.release(t, "未知专辑", false)
	f.run(t)
	for _, id := range []string{a, b} {
		f.result(t, id, identFirst, "matched")
	}
	f.count(t, 2, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='release' AND external_id='album-1'`, identFirst)
	// 盘点时仍显示插件补出的标题，但不能用它和本地曲表归组。
	f.count(t, 1, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND field='album_title' AND shown AND source=$2`, b, identFirst)
	requireCurationOK(t, curation.NewWriter(f.database, f.dataDirectory, nil).ReconcileLocalAlbumGroups(t.Context()))
	f.count(t, 2, `SELECT count(*) FROM releases WHERE (id=$1 AND group_id=$2) OR (id=$3 AND group_id=$4)`, a, groupA, b, groupB)
	f.count(t, 0, `SELECT count(*) FROM external_links WHERE source=$1 AND object_type='artist'`, identFirst)
	pair, err := curation.ReadReleaseMergeEvidence(t.Context(), f.database, a, b, nil, false)
	requireCurationOK(t, err)
	for _, member := range []curation.MergeReleaseEvidence{pair.Target, pair.Source} {
		if member.ExternalID != "" || member.OperationID != "" || member.RecordingCount != 0 {
			t.Errorf("整张并入读到了插件证据 %+v", member)
		}
	}
	f.count(t, 2, `SELECT count(*) FROM release_effective WHERE id IN ($1,$2) AND year=2024`, a, b)
	fixture := &curationFixture{operationsEnvironment: &operationsEnvironment{groupEnvironment: &groupEnvironment{application: f.integrationTestApplication, admin: f.admin, a: a}}}
	reverted := fixture.scope(t, curation.Scope{Kind: "provider", Provider: identFirst}, "", uuid.New(), "revert-identification")
	if reverted.Reverted == 0 || len(reverted.Skipped) != 0 {
		t.Errorf("按来源撤销 %+v", reverted)
	}
	check := func() {
		f.count(t, 0, `SELECT count(*) FROM external_links WHERE source=$1`, identFirst)
		f.count(t, 0, `SELECT count(*) FROM release_external_values WHERE source=$1`, identFirst)
		f.count(t, 2, `SELECT count(*) FROM release_effective WHERE id IN ($1,$2) AND year IS NULL AND label='原有厂牌'`, a, b)
	}
	check()
	f.run(t)
	check()
	f.result(t, a, identFirst, "unmatched")
}

func TestPostgreSQLPluginIdentificationLocalGroupEvidence(t *testing.T) {
	f := newIdentificationFixture(t, "group-a")
	a, _ := f.release(t, identTitle, false)
	b, _ := f.release(t, "未知专辑", false)
	mustExec(t, f.integrationTestApplication, `UPDATE releases SET album_artist=NULL WHERE id=$1`, b)
	refreshFixtureLayers(t, f.integrationTestApplication, b)
	f.run(t)
	for _, id := range []string{a, b} {
		f.result(t, id, identFirst, "matched")
	}

	writer := curation.NewWriter(f.database, f.dataDirectory, nil)
	checkArtist := func(artist, albumArtist string, groups int) {
		t.Helper()
		mustExec(t, f.integrationTestApplication, `UPDATE releases SET title=$2,artist=$3,album_artist=nullif($4,'') WHERE id=$1`, b, identTitle, artist, albumArtist)
		refreshFixtureLayers(t, f.integrationTestApplication, b)
		f.count(t, 1, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND field='album_artist' AND shown AND source=$2`, b, identFirst)
		requireCurationOK(t, writer.ReconcileLocalAlbumGroups(t.Context()))
		f.count(t, groups, `SELECT count(DISTINCT group_id) FROM releases WHERE id IN ($1,$2)`, a, b)
	}
	// 插件遮住的扫描占位名仍不能归组。扫描专辑艺人缺失时，才按发行艺人核对。
	checkArtist(identArtist, "未知艺人", 2)
	checkArtist("另一合成乐团", "", 2)
	checkArtist(identArtist, "", 1)
}

func TestPostgreSQLPluginIdentificationUpgrade(t *testing.T) {
	f := newIdentificationFixture(t, "group-a")
	id, _ := f.release(t, "合成未收录专辑", false)
	f.run(t)
	f.result(t, id, identFirst, "unmatched")
	versionSQL := `SELECT body->>'plugin_sha256' FROM external_snapshots WHERE entity_type='identification' AND entity_id=$1 AND source=$2`
	old := programString(t, f.integrationTestApplication, versionSQL, id, identFirst)
	f.addPlugin(t, identFirst, "2.0.0")
	f.run(t)
	f.result(t, id, identFirst, "unmatched")
	if got := programString(t, f.integrationTestApplication, versionSQL, id, identFirst); got == old {
		t.Error("升级后未使用新版重判快照")
	}
	f.wantCalls(t, identFirst+"/by-name")
}

func TestPostgreSQLPluginIdentificationUpgradeNameDigest(t *testing.T) {
	f := newIdentificationFixture(t, "group-a")
	app := f.integrationTestApplication
	f.enable(t, "musicbrainz", true)
	matched := seedFileIDRelease(t, f, fileIDMBAlbum, fileIDMBArtist, "", fileIDMBTracks, true)
	unmatched, _ := f.release(t, "合成未收录专辑", false)
	f.run(t)
	f.result(t, matched, "musicbrainz", "matched")
	f.result(t, unmatched, "musicbrainz", "unmatched")
	f.result(t, unmatched, identFirst, "unmatched")

	digest := func(data []any) string {
		t.Helper()
		raw, err := json.Marshal(data)
		requireCurationOK(t, err)
		value := sha256.Sum256(raw)
		return hex.EncodeToString(value[:])
	}
	writer := curation.NewWriter(app.database, app.dataDirectory, nil)
	evidence, err := writer.LoadCurationEvidence(t.Context(), []string{matched, unmatched})
	requireCurationOK(t, err)
	hash := programString(t, app, `SELECT sha256 FROM source_plugins WHERE 'plugin:'||id=$1`, identFirst)
	versions := digest([]any{[2]string{identFirst, hash}})
	localDigest := func(id string) string {
		t.Helper()
		e := evidence[id]
		return digest([]any{program.IdentityDigest(e), e.FileDigest, nil})
	}
	// 旧版未认出时已查名字，已认出且无编号时只留下空工作结论。
	oldTrue := digest([]any{localDigest(unmatched), versions, 4, true})
	oldFalse := digest([]any{localDigest(matched), versions, 4, false})
	const snapshot = `FROM external_snapshots WHERE source=$2 AND entity_type='identification' AND entity_id=$1 AND request='plugin_search'`
	const snapshotIdentity = `SELECT body->>'identity' ` + snapshot
	const snapshotTime = `SELECT fetched_at::text ` + snapshot
	const work = `WHERE subject='plugin_release' AND target_id=$1`
	stable := b3WorkState(t, app, "plugin_release", unmatched)
	if stable.InputDigest != oldTrue || programString(t, app, snapshotIdentity, unmatched, identFirst) != digest([]any{localDigest(unmatched), nil, true}) {
		t.Fatalf("旧版允许名字查询的工作摘要或快照身份不一致，工作状态 %+v", stable)
	}
	fetched := programString(t, app, snapshotTime, unmatched, identFirst)
	mustExec(t, app, `UPDATE curation_work_states SET input_digest=$2,status='done',needs_work=false,result='{}' `+work, matched, oldFalse)
	mustExec(t, app, `DELETE FROM curation_release_match_results WHERE release_id=$1 AND source=$2`, matched, identFirst)
	mustExec(t, app, `DELETE `+snapshot, matched, identFirst)
	cache, err := filepath.Glob(filepath.Join(app.dataDirectory, "sources", "cache", identFirst+".*"))
	requireCurationOK(t, err)
	if len(cache) == 0 {
		t.Fatal("缺少插件 HTTP 缓存夹具")
	}
	for _, dir := range cache {
		requireCurationOK(t, os.RemoveAll(dir))
	}

	var statusAtSearch string
	var statusErr error
	f.mock.mu.Lock()
	f.mock.calls = nil
	f.mock.observeNameSearch = func(r *http.Request) {
		statusErr = app.database.QueryRowContext(r.Context(), `SELECT status FROM curation_work_states `+work, matched).Scan(&statusAtSearch)
	}
	f.mock.mu.Unlock()
	f.run(t)
	f.mock.mu.Lock()
	status, searchErr := statusAtSearch, statusErr
	f.mock.mu.Unlock()
	requireCurationOK(t, searchErr)
	if status != "pending" {
		t.Fatalf("旧摘要发行开始名字查询时的队列状态为 %q，期望 pending", status)
	}
	f.wantCalls(t, identFirst+"/by-name")
	f.result(t, matched, identFirst, "unmatched")
	state := b3WorkState(t, app, "plugin_release", matched)
	if want := digest([]any{localDigest(matched), versions, 4, true}); state.InputDigest != want {
		t.Errorf("升级后工作摘要为 %q，期望 %q", state.InputDigest, want)
	}
	if current := b3WorkState(t, app, "plugin_release", unmatched); current.Status != "unmatched" || current.InputDigest != oldTrue || current.Generation != stable.Generation || !current.UpdatedAt.Equal(stable.UpdatedAt) {
		t.Fatalf("旧版已查名字的发行被重新排队：之前 %+v，之后 %+v", stable, current)
	}
	// 让同一输入再次领取，保留旧版快照并验证离线复用。
	mustExec(t, app, `UPDATE curation_work_states SET status='pending',needs_work=true `+work, unmatched)
	f.run(t)
	f.wantCalls(t, identFirst+"/by-name")
	if got := b3WorkState(t, app, "plugin_release", unmatched); got.Status != "unmatched" || programString(t, app, snapshotTime, unmatched, identFirst) != fetched {
		t.Fatalf("旧版名字快照未复用：%+v", got)
	}
}
