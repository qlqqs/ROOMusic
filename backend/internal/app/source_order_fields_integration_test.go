package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/maintenance"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestPostgreSQLSourceOrderRefreshFields(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	h := &pluginTestHost{integrationTestApplication: app, admin: f.admin}
	manifest, wasm := examplePluginFiles(t, "track-flat-demo")
	first := "plugin:" + manifest.ID
	h.install(t, manifest, wasm, sources.TrackSearch)
	manifest.ID, manifest.Name = "track-order-a", "第二个曲目源"
	second := "plugin:" + manifest.ID
	h.install(t, manifest, wasm, sources.TrackSearch)
	f.enable(t)

	f.apply(t, f.a, first, "", map[string]any{"label": "甲厂牌"})
	f.apply(t, f.a, second, "", map[string]any{"label": "乙厂牌"})
	f.apply(t, f.b, first, "", map[string]any{"label": "单一厂牌"})
	f.apply(t, f.b, second, "", map[string]any{"catalog_number": "ONLY-2"})

	trackRelease, _ := insertGroupedRelease(t, app, f.rootID, groupedRelease{title: "曲目字段夹具", artist: "未知艺术家", tracks: []string{"present"}})
	track, _ := externalTrack(t, app, trackRelease)
	applyTrackAuto(t, f, trackAutoRequest(track, trackRelease, first, "", map[string]any{"artist": "曲目甲艺人"}))
	applyTrackAuto(t, f, trackAutoRequest(track, trackRelease, second, "", map[string]any{"artist": "曲目乙艺人"}))

	const releaseLabel = `SELECT label FROM release_effective WHERE id=$1`
	const trackArtist = `SELECT artist FROM track_effective WHERE id=$1`
	checkDisplay := func(label, artist string) {
		t.Helper()
		if got := programString(t, app, releaseLabel, f.a); got != label {
			t.Errorf("生效厂牌为 %q，期望 %q", got, label)
		}
		if got := programString(t, app, trackArtist, track); got != artist {
			t.Errorf("生效曲目艺人为 %q，期望 %q", got, artist)
		}
	}
	// 安装顺序与插件 ID 字母序相反，确保默认取值也使用先后表。
	checkDisplay("甲厂牌", "曲目甲艺人")
	const layerVersion = `SELECT xmin::text FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL AND field='label' AND shown`
	unchanged := programString(t, app, layerVersion, f.b)
	before := programString(t, app, layerVersion, f.a)

	r := h.call(t, "GET", sourceOrderAPI, nil, 200)
	order := readSourceOrder(t, r, sources.Identification)
	h.call(t, "PUT", sourceOrderAPI+"/identification", sourceOrderWrite{order.Version, []string{"musicbrainz", second, first}}, 200)
	var raw []byte
	requireCurationOK(t, app.database.QueryRowContext(t.Context(),
		`SELECT to_jsonb(ARRAY(SELECT release_id::text FROM catalog_external_order_refresh ORDER BY release_id::text))`).Scan(&raw))
	var queued []string
	requireCurationOK(t, json.Unmarshal(raw, &queued))
	want := []string{f.a, trackRelease}
	slices.Sort(want)
	if !slices.Equal(queued, want) {
		t.Fatalf("待刷新发行为 %v，期望 %v", queued, want)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		maintenance.RunExternalOrderRefresh(ctx, app.database, slog.New(slog.NewTextHandler(io.Discard, nil)))
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for countRows(t, app, "SELECT count(*) FROM catalog_external_order_refresh") > 0 {
		select {
		case <-ctx.Done():
			t.Fatal("目录维护任务未清空来源先后刷新队列")
		case <-tick.C:
		}
	}
	checkDisplay("乙厂牌", "曲目乙艺人")
	if got := programString(t, app, layerVersion, f.a); got == before {
		t.Errorf("竞争发行的字段行仍为原事务版本 %s", got)
	}
	if got := programString(t, app, layerVersion, f.b); got != unchanged {
		t.Errorf("无同字段竞争的发行也被刷新，事务版本 %s，原版本 %s", got, unchanged)
	}
}
