package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/plugins"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/upstreammock"
)

const pluginInvalidManifestSample = "plugins/invalid-manifest"

func TestPostgreSQLPluginInvalidManifest(t *testing.T) {
	mock, err := upstreammock.New(upstreammock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(mock)
	t.Cleanup(server.Close)
	h := newPluginTestHost(t, server.URL)
	h.allowedRoot = h.dataDirectory
	ctx := curation.WithManualSourceActor(t.Context(), h.admin.id)
	query := sources.TrackSearchQuery{Title: "潮汐信箱", Artist: "纸屿"}

	broken, brokenWASM := examplePluginFiles(t, "track-flat-demo")
	for i := 1; i <= 16; i++ {
		broken.Upstreams = append(broken.Upstreams, plugins.Upstream{
			ID: fmt.Sprintf("extra-%d", i), BaseURL: fmt.Sprintf("https://tracks.example.org/extra-%d", i),
		})
	}
	for i, suffix := range "abcdefghi" {
		broken.Keys = append(broken.Keys, plugins.Key{
			Name: "key_" + string(suffix), Optional: true, Upstream: broken.Upstreams[i+1].ID,
			Inject: plugins.Injection{In: "header", Name: "X-Fixture-Key"},
		})
	}
	healthy, healthyWASM := examplePluginFiles(t, "track-nested-demo")
	brokenID, healthyID := "plugin:"+broken.ID, "plugin:"+healthy.ID
	h.install(t, broken, brokenWASM, sources.TrackSearch)
	h.enable(t, brokenID, true)
	h.install(t, healthy, healthyWASM, sources.TrackSearch, sources.AlbumSearch, sources.AlbumTracks)
	h.enable(t, healthyID, true)

	list := func() (*httptest.ResponseRecorder, []plugins.Item) {
		t.Helper()
		response := h.call(t, http.MethodGet, pluginAPIBase, nil, http.StatusOK)
		var body struct{ Items []plugins.Item }
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || len(body.Items) != 2 {
			t.Fatalf("插件列表应包含两个插件，实际 %s，错误 %v", response.Body, err)
		}
		return response, body.Items
	}
	search := func(id string) {
		t.Helper()
		got, err := h.gate.SearchTracks(ctx, id, query)
		if err != nil || len(got.Items) != 2 || got.Items[0].Source != id || got.Items[0].ExternalID != "42" {
			t.Fatalf("插件 %s 应能查到示例曲目，实际 %+v，错误 %v", id, got, err)
		}
	}

	_, items := list()
	if !reflect.DeepEqual(items[0].Manifest, broken) || !items[0].Enabled {
		t.Fatalf("列表应完整保留 17 个上游和 9 把密钥的清单，实际 %+v", items[0])
	}
	h.store.Close()
	mustExec(t, h.integrationTestApplication, `UPDATE source_plugins SET manifest='{}' WHERE id=$1`, broken.ID)
	h.open(t)

	response, items := list()
	if items[0].Manifest.ID != broken.ID || items[0].Enabled || items[0].DisabledReason != "invalid_manifest" {
		t.Fatalf("损坏的插件应保留安装标识并停用，实际 %+v", items[0])
	}
	if items[1].Manifest.ID != healthy.ID || !items[1].Enabled || items[1].DisabledReason != "" {
		t.Fatalf("另一个插件的状态应保持启用，实际 %+v", items[1])
	}
	samples := newAPISampleRecorder(t, h.integrationTestApplication)
	samples.scope = pluginInvalidManifestSample
	samples.forbid(h.admin.token)
	samples.record(pluginInvalidManifestSample, response, http.StatusOK)
	samples.finish()
	_, err = h.gate.SearchTracks(ctx, brokenID, query)
	requirePluginGateError(t, err, "source_disabled")
	requireAPIError(t, h.request(t, http.MethodPut, curationBase+"/sources/"+brokenID, map[string]bool{"enabled": true}, &h.admin, nil), http.StatusConflict, "invalid_manifest")
	search(healthyID)

	h.install(t, broken, brokenWASM, sources.TrackSearch)
	_, items = list()
	if !reflect.DeepEqual(items[0].Manifest, broken) || items[0].Enabled || items[0].DisabledReason != "" {
		t.Fatalf("重新上传后应恢复清单并等待启用，实际 %+v", items[0])
	}
	h.enable(t, brokenID, true)
	search(brokenID)
}
