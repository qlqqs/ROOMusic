package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

const sourceOrderAPI = curationBase + "/source-order"
const sourceOrderSamples = "curation/source-order"

type sourceOrderWrite struct {
	Version int64    `json:"version"`
	Sources []string `json:"sources"`
}

func readSourceOrder(t *testing.T, r *httptest.ResponseRecorder, capability sources.Capability) curation.SourceOrder {
	t.Helper()
	var list struct{ Items []curation.SourceOrder }
	if err := json.Unmarshal(r.Body.Bytes(), &list); err != nil || r.Code != http.StatusOK {
		t.Fatalf("读取来源先后返回 HTTP %d %s，解码错误 %v", r.Code, r.Body, err)
	}
	for _, item := range list.Items {
		if item.Capability == capability {
			return item
		}
	}
	t.Fatalf("来源先后缺少 %s：%+v", capability, list.Items)
	return curation.SourceOrder{}
}

func requireSourceOrderIDs(t *testing.T, item curation.SourceOrder, want ...string) {
	t.Helper()
	var ids []string
	for _, source := range item.Sources {
		ids = append(ids, source.ID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("%s 来源先后为 %v，期望 %v", item.Capability, ids, want)
	}
}

func TestPostgreSQLSourceOrderAPI(t *testing.T) {
	app := newIntegrationTestApplication(t)
	h := &pluginTestHost{integrationTestApplication: app, admin: app.createUser(t, "admin")}
	member := app.createUser(t, "user")
	requireAPIError(t, app.request(t, "GET", sourceOrderAPI, nil, &member, nil), 403, "forbidden")
	requireAPIError(t, app.request(t, "PUT", sourceOrderAPI+"/lyrics", sourceOrderWrite{0, []string{"lrclib"}}, &member, nil), 403, "forbidden")
	initial := h.call(t, "GET", sourceOrderAPI, nil, 200)
	for _, tc := range []struct {
		capability sources.Capability
		ids        []string
	}{
		{sources.Identification, []string{"musicbrainz"}},
		{sources.CoverArt, []string{"coverartarchive"}},
		{sources.LyricsLookup, []string{"lrclib"}},
		{sources.ArtistImageLookup, []string{"fanarttv", "theaudiodb", "commons"}},
		{sources.ArtistBioLookup, []string{"wikipedia", "theaudiodb"}},
	} {
		item := readSourceOrder(t, initial, tc.capability)
		requireSourceOrderIDs(t, item, tc.ids...)
		if item.Version != 0 {
			t.Fatalf("初始来源版本有误：%+v", item)
		}
	}

	manifest, wasm := demoPluginFiles(t)
	h.install(t, manifest, wasm, sources.LyricsLookup, sources.ArtistBioLookup)
	manifest, wasm = examplePluginFiles(t, "track-flat-demo")
	identificationPlugin := "plugin:" + manifest.ID
	h.install(t, manifest, wasm, sources.TrackSearch)
	samples := newAPISampleRecorder(t, app)
	samples.scope = sourceOrderSamples
	samples.forbid(h.admin.token)
	defaults := h.call(t, "GET", sourceOrderAPI, nil, 200)
	samples.record(sourceOrderSamples+"/default", defaults, 200)
	lyrics := readSourceOrder(t, defaults, sources.LyricsLookup)
	requireSourceOrderIDs(t, lyrics, "lrclib", demoPluginSource)
	identification := readSourceOrder(t, defaults, sources.Identification)
	requireSourceOrderIDs(t, identification, "musicbrainz", identificationPlugin)

	move := sourceOrderWrite{lyrics.Version, []string{demoPluginSource, "lrclib"}}
	result := h.call(t, "PUT", sourceOrderAPI+"/lyrics", move, 200)
	var saved curation.SourceOrder
	if err := json.Unmarshal(result.Body.Bytes(), &saved); err != nil || saved.Capability != sources.LyricsLookup || saved.Version != lyrics.Version+1 {
		t.Fatalf("保存歌词先后后的能力或版本有误：%s，解码错误 %v", result.Body, err)
	}
	requireSourceOrderIDs(t, saved, demoPluginSource, "lrclib")
	h.call(t, "PUT", sourceOrderAPI+"/identification", sourceOrderWrite{identification.Version, []string{identificationPlugin, "musicbrainz"}}, 200)
	adjusted := h.call(t, "GET", sourceOrderAPI, nil, 200)
	samples.record(sourceOrderSamples+"/adjusted", adjusted, 200)
	requireSourceOrderIDs(t, readSourceOrder(t, adjusted, sources.Identification), identificationPlugin, "musicbrainz")
	lyrics = readSourceOrder(t, adjusted, sources.LyricsLookup)
	requireSourceOrderIDs(t, lyrics, demoPluginSource, "lrclib")
	if lyrics.Version != saved.Version {
		t.Fatalf("重读版本为 %d，保存版本为 %d", lyrics.Version, saved.Version)
	}
	cover := readSourceOrder(t, adjusted, sources.CoverArt)
	requireSourceOrderIDs(t, cover, "coverartarchive")
	if cover.Version != 0 {
		t.Fatalf("保存歌词先后改动了封面版本：%+v", cover)
	}

	stale := app.request(t, "PUT", sourceOrderAPI+"/lyrics", sourceOrderWrite{move.Version, []string{"lrclib", demoPluginSource}}, &h.admin,
		map[string]string{"X-Request-ID": sampleRequestID})
	requireAPIError(t, stale, 409, "order_conflict")
	samples.record(sourceOrderSamples+"/conflict", stale, 409)
	samples.finish()
}

func TestPostgreSQLSourceOrderPluginLifecycle(t *testing.T) {
	app := newIntegrationTestApplication(t)
	h := &pluginTestHost{integrationTestApplication: app, admin: app.createUser(t, "admin")}
	manifest, wasm := examplePluginFiles(t, "track-flat-demo")
	first := "plugin:" + manifest.ID
	h.install(t, manifest, wasm, sources.TrackSearch)
	secondManifest := manifest
	secondManifest.ID, secondManifest.Name = "track-order-z", "第二个曲目源"
	h.install(t, secondManifest, wasm, sources.TrackSearch)
	second := "plugin:" + secondManifest.ID
	read := func() curation.SourceOrder {
		t.Helper()
		return readSourceOrder(t, h.call(t, "GET", sourceOrderAPI, nil, 200), sources.Identification)
	}
	order := read()
	requireSourceOrderIDs(t, order, "musicbrainz", first, second)
	requirePriorities := func(t *testing.T, ids ...string) {
		t.Helper()
		var got []string
		raw := programString(t, app, `SELECT jsonb_agg(source ORDER BY priority)::text FROM curation_identification_order`)
		requireCurationOK(t, json.Unmarshal([]byte(raw), &got))
		if !slices.Equal(got, ids) {
			t.Fatalf("识别顺序视图返回 %v，期望 %v", got, ids)
		}
		for i, id := range ids {
			b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_identification_order WHERE source=$1 AND priority=$2`, id, i)
		}
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_source_order WHERE capability='identification'`)
	requirePriorities(t, "musicbrainz", first, second)
	const path = sourceOrderAPI + "/identification"
	for _, tc := range []struct {
		name string
		ids  []string
	}{
		{"漏交来源", []string{"musicbrainz", first}},
		{"换成未知来源", []string{"musicbrainz", first, "plugin:unknown"}},
		{"重复来源", []string{"musicbrainz", first, first}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := app.request(t, "PUT", path, sourceOrderWrite{order.Version, tc.ids}, &h.admin, nil)
			requireAPIError(t, r, 400, "invalid_input")
			got := read()
			requireSourceOrderIDs(t, got, "musicbrainz", first, second)
			if got.Version != order.Version {
				t.Errorf("拒绝请求后版本为 %d，原版本为 %d", got.Version, order.Version)
			}
		})
	}

	t.Run("移动 MusicBrainz", func(t *testing.T) {
		h.call(t, "PUT", path, sourceOrderWrite{order.Version, []string{second, "musicbrainz", first}}, 200)
		got := read()
		requireSourceOrderIDs(t, got, second, "musicbrainz", first)
		if got.Version != order.Version+1 {
			t.Fatalf("保存后的版本为 %d，原版本为 %d", got.Version, order.Version)
		}
		requirePriorities(t, second, "musicbrainz", first)
	})
	saved := read()

	thirdManifest := manifest
	thirdManifest.ID, thirdManifest.Name = "track-order-a", "第三个曲目源"
	h.install(t, thirdManifest, wasm, sources.TrackSearch)
	third := "plugin:" + thirdManifest.ID
	appended := read()
	requireSourceOrderIDs(t, appended, second, "musicbrainz", first, third)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_source_order WHERE capability='identification' AND source=$1`, third)
	requirePriorities(t, second, "musicbrainz", first, third)
	if appended.Version != saved.Version+1 {
		t.Fatalf("追加后的版本为 %d，原版本为 %d", appended.Version, saved.Version)
	}

	secondManifest.Name, secondManifest.Version = "更新的曲目源", "2.0.0"
	h.install(t, secondManifest, wasm, sources.TrackSearch)
	replaced := read()
	requireSourceOrderIDs(t, replaced, second, "musicbrainz", first, third)
	if replaced.Sources[0].Name != secondManifest.Name || replaced.Version != appended.Version {
		t.Fatalf("替换后的名称、位置或版本有误：%+v", replaced)
	}

	h.call(t, "DELETE", pluginAPIBase+"/"+secondManifest.ID, nil, 204)
	deleted := read()
	requireSourceOrderIDs(t, deleted, "musicbrainz", first, third)
	if deleted.Version != replaced.Version+1 {
		t.Fatalf("删除后的版本为 %d，原版本为 %d", deleted.Version, replaced.Version)
	}
	b3RequireCount(t, app, 0, "SELECT count(*) FROM curation_source_order WHERE source=$1", second)
}
