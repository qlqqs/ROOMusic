package app

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func requireAlbumTypeDetail(t *testing.T, app *integrationTestApplication, user *integrationTestUser, releaseID string, want []string) catalog.ReleaseDetail {
	t.Helper()
	var detail catalog.ReleaseDetail
	getJSON(t, app, user, "/api/v1/releases/"+releaseID, &detail)
	if !slices.Equal(detail.AlbumTypes, want) {
		t.Fatalf("发行详情显示类型 %q，期望 %q", detail.AlbumTypes, want)
	}
	return detail
}

func TestPostgreSQLAlbumTypeExactRelease(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	_, remote := f.tagged(t)
	remote.Group.PrimaryType = "Album"
	remote.Group.SecondaryTypes = []string{"Live", "Compilation"}
	f.source.releases[remote.ID] = remote

	f.run(t)
	f.assertRelease(t, f.a, "matched", "tag_id")
	f.assertCount(t, 1, `SELECT count(*) FROM external_links
		WHERE object_type='release' AND source='musicbrainz' AND object_id=$1 AND external_id=$2`, f.a, remote.ID)
	f.assertCount(t, 1, `SELECT count(*) FROM (SELECT * FROM catalog_automatic_values WHERE track_id IS NULL)
		WHERE release_id=$1 AND field='album_types' AND list_value=ARRAY['Album','Compilation','Live']`, f.a)
}

func TestPostgreSQLAlbumTypeTagPrecedesExternalAndUndo(t *testing.T) {
	artist := metricArtist{ID: uuid.New(), Name: "合成类型艺人"}
	sample := cMatchAlbum("合成标签单曲", artist.Name, 3, artist.ID)
	sample.External.Artists = []metricArtist{artist}
	sample.Local.Tags = map[string]string{
		"RELEASETYPE":         "single",
		"MUSICBRAINZ_ALBUMID": sample.External.Releases[0].ID,
	}
	clock := newProgramClock()
	app, _, _ := newCurationMockApplication(t, writeMetricCatalog(t, []metricSample{sample}), clock)
	admin := app.createUser(t, "admin")
	b3Root(t, app)
	writeMetricSample(t, app.allowedRoot, sample)
	scanAndConfirmCuration(t, app, &admin)
	publishSearch(t, app)
	release := metricScannedEntry(t, app, sample).release
	requireAlbumTypeDetail(t, app, &admin, release, []string{"Single"})

	b3Enable(t, app, admin)
	clock.advance(t, time.Minute)
	requireAlbumTypeDetail(t, app, &admin, release, []string{"Single"})
	operation := programString(t, app, `SELECT operation_id FROM catalog_automatic_values WHERE track_id IS NULL AND release_id=$1 AND field='album_types' AND list_value=ARRAY['Album']`, release)
	cMatchFixture(app, admin).undo(t, operation)
	requireAlbumTypeDetail(t, app, &admin, release, []string{"Single"})
}

func TestPostgreSQLAlbumTypeManualCorrectionSurvivesRematch(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	track, remote := f.tagged(t)
	remote.Group.PrimaryType = "Album"
	f.source.releases[remote.ID] = remote
	app := f.application
	f.run(t)
	f.assertRelease(t, f.a, "matched", "tag_id")

	patch := func(change map[string]any) {
		t.Helper()
		var detail catalog.ReleaseDetail
		getJSON(t, app, &f.admin, "/api/v1/releases/"+f.a, &detail)
		body := correctionBody(int(detail.Revision), map[string]any{"album_types": change})
		response := app.request(t, http.MethodPatch, "/api/v1/releases/"+f.a+"/corrections", body, &f.admin, idempotencyHeader(uuid.New()))
		if response.Code != http.StatusOK {
			t.Fatalf("修正类型返回 HTTP %d，响应 %s", response.Code, response.Body)
		}
	}
	patch(setChange([]string{"EP"}))

	// 模拟同一文件重新扫描后触发匹配，上游此时给出另一种类型。
	remote.Group.PrimaryType = "Broadcast"
	f.source.releases[remote.ID] = remote
	lookups := f.source.callCount("ReleaseByID")
	previous := f.stateFor(t, "release", f.a)
	mustExec(t, app, `UPDATE tracks SET source_size=100 WHERE id=$1`, track)
	programFinishedScan(t, f.application, f.a)
	f.clock.advance(t, time.Minute)
	current := f.assertRelease(t, f.a, "matched", "tag_id")
	if current.Generation <= previous.Generation || f.source.callCount("ReleaseByID") <= lookups {
		t.Fatal("重新扫描后未按已有 MusicBrainz 版本再次匹配")
	}
	detail := requireAlbumTypeDetail(t, app, &f.admin, f.a, []string{"EP"})
	if detail.FieldLayers["album_types"].Layer != "manual" {
		t.Errorf("发行详情缺少人工修正标记，实际字段 %v", detail.FieldLayers)
	}

	patch(clearChange)
	requireAlbumTypeDetail(t, app, &f.admin, f.a, []string{"Broadcast"})
}

func TestPostgreSQLAlbumTypeCorrectionValidation(t *testing.T) {
	env := newCorrectionsEnvironment(t)
	for _, tc := range []struct {
		name  string
		types []string
	}{
		{name: "多个主类型", types: []string{"Album", "Single"}},
		{name: "表外值", types: []string{"Live Album"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := correctionBody(1, map[string]any{"album_types": setChange(tc.types)})
			response := env.patch(t, &env.admin, env.releaseID, uuid.New(), body)
			requireAPIError(t, response, http.StatusBadRequest, "invalid_correction")
			if !strings.Contains(response.Body.String(), "专辑类型") {
				t.Errorf("校验错误应指出专辑类型字段，响应 %s", response.Body)
			}
		})
	}
	if operations, corrections, revision := env.counts(t); operations != 0 || corrections != 0 || revision != 1 {
		t.Fatalf("被拒绝的修正留下 %d 条操作、%d 条修正，发行版本 %d", operations, corrections, revision)
	}
}
