package app

import (
	"net/http"

	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
)

func patrolModelOptions(clock *programClock) Option {
	return WithCurationModel(true, model.Options{Now: clock.options().Now, PollInterval: 10 * time.Millisecond, BatchSize: 1})
}

func setPatrolTestSource(t *testing.T, app *integrationTestApplication, admin *integrationTestUser, source string, enabled bool) {
	t.Helper()
	resp := app.request(t, http.MethodPut, curationBase+"/sources/"+source, map[string]bool{"enabled": enabled}, admin, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("设置来源 %s 返回 %d：%s", source, resp.Code, resp.Body)
	}
}

func TestPostgreSQLCorrectionUntypedFilenamesUseCorrectionScope(t *testing.T) {
	var s metricSample
	for _, sample := range loadMetricSamples(t) {
		if sample.ID == "poor-01" {
			s = sample
			break
		}
	}
	if s.ID == "" {
		t.Fatal("缺少无标签夹具 poor-01")
	}
	clock, endpoint := newProgramClock(), newMetricsModel(t)
	app, mock, upstream := newCurationMockApplication(t, writeMetricCatalog(t, []metricSample{s}), clock, patrolModelOptions(clock))
	admin := app.createUser(t, "admin")
	b3Root(t, app)
	publishSearch(t, app)
	writeMetricSample(t, app.allowedRoot, s)
	scanAndConfirmCuration(t, app, &admin)
	entry := metricScannedEntry(t, app, s)
	evidence, err := catalog.LoadCurationEvidence(t.Context(), app.database, []string{entry.release})
	requireCurationOK(t, err)
	first := evidence[entry.release].Tracks[0]
	if !first.ArtistPlaceholder || first.Title != "灯塔合奏 - 旧灯之晨" || first.Authenticity["title"] != metadata.Inferred ||
		first.TitleObservation.Source != "filename_fallback" || first.ArtistObservation.Source != "display_fallback" {
		t.Fatalf("无标签扫描应保留原文件名片段和占位艺人：%+v", first)
	}
	endpoint.configure(t, app, &admin, map[string]metricsModelTarget{entry.release: {SampleID: s.ID}}, upstream)
	for name, id := range entry.artists {
		endpoint.setTargets(map[string]metricsModelTarget{id: {SampleID: s.ID, ArtistID: s.Expect.Artists[name]}})
	}
	requireStewardAPIStatus(t, app.request(t, http.MethodPut, curationBase+"/settings",
		map[string]bool{"enabled": true, "correction_enabled": true}, &admin, nil), http.StatusOK)
	metricDrain(t, app, &admin, clock, endpoint, entry)
	usage := endpoint.usage()[s.ID]
	if usage["local_cleanup"].Calls != 0 || usage["correction"].Calls != 1 || usage["select"].Calls+usage["lookup"].Calls+usage["web"].Calls != 0 {
		t.Errorf("无标签范围应进入修正层：%v", usage)
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM curation_pending_items WHERE kind='local_cleanup' AND target_id=$1`, entry.release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='label'`, entry.release)
	b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE object_type='track' AND object_id=ANY($1::uuid[])`, entry.tracks)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_scopes WHERE $1::uuid=ANY(release_ids) AND status='done'`, entry.release)
	for _, req := range cMatchRequests(t, mock) {
		if req.Path == "/musicbrainz/ws/2/release" && req.Query.Get("query") != "" {
			t.Errorf("没有可核实修正时不应凭占位值查发行：%s", req.Query.Get("query"))
		}
	}
}

func TestPostgreSQLCorrectionTitlePreservesTrackPositions(t *testing.T) {
	s := assistAlbum("local-title", "合成目录", "合成专辑", "合成艺人",
		assistSong("01.flac", "纸灯 (Live) [FLAC]", "3"),
		assistSong("02.flac", "潮讯", "8"))
	for i := range s.Local.Tracks {
		s.Local.Tracks[i].Tags["DISCNUMBER"] = "2"
	}
	app, admin := assistScanFixture(t, s)
	release := assistReleaseAt(t, app, "合成目录/01.flac")
	before := assistSnapshot(t, app)
	projectCorrections(t, app, release)
	b3Enable(t, app, admin)
	writer := curation.NewWriter(app.database, app.dataDirectory, nil)
	run, item := claimCorrection(t, writer)
	var fields []curation.FillField
	for _, file := range item.Releases[0].Files {
		value, quote := "凭空编造曲名", "潮讯"
		if strings.HasSuffix(file.Path, "01.flac") {
			value, quote = "纸灯 (Live)", "纸灯 (Live) [FLAC]"
		}
		fields = append(fields, curation.FillField{Target: file.ID, Field: "title", Value: value, Source: curation.FillCitation{File: file.ID, Tag: "title", Quote: quote}})
		fields = append(fields, curation.FillField{Target: file.ID, Field: "track_number", Value: "1", Source: curation.FillCitation{File: file.ID, Tag: "title", Quote: quote}})
	}
	batch, err := writer.OpenBatch(t.Context(), "model")
	requireCurationOK(t, err)
	requireCurationOK(t, writer.CompleteCorrection(t.Context(), run, batch.ID, admin.id, "mock-model", item, curation.CheckFillFields(item, fields)))
	if got := assistSnapshot(t, app); got != before {
		t.Fatalf("修正改变了扫描值、碟号或曲序：%s -> %s", before, got)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM (SELECT * FROM catalog_automatic_values WHERE track_id IS NOT NULL) v JOIN operations o ON o.id=v.operation_id
		WHERE v.field='title' AND v.text_value='纸灯 (Live)' AND v.writer_level=1 AND o.origin->>'mode'='model_correction'`)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM curation_correction_values
		WHERE track_id IS NOT NULL AND field='title' AND value='凭空编造曲名' AND unverified`)
	b3RequireCount(t, app, 2, `SELECT count(*) FROM catalog_automatic_values WHERE track_id IS NOT NULL`)
}
