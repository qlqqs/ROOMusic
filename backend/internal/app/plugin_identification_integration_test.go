package app

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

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
