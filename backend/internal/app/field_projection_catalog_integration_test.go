package app

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/governance"
	catalogtools "github.com/qlqq/roomusic/backend/internal/catalog/stewardtools"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

func TestPostgreSQLFieldProjectionClaimTriggers(t *testing.T) {
	f := newClaimEnvironment(t)
	app := f.application
	a, b := projectedField{f.a, "", "title"}, projectedField{f.b, "", "title"}
	a.requireDisplay(t, app, "manual", "我改过的 A")
	var op string
	t.Run("claim", func(t *testing.T) {
		rev, sourceRev, token := f.previewToken(t)
		resp := f.claim(t, &f.admin, f.b, uuid.New(), claimBody(rev, sourceRev, f.a, token))
		requireProjectionResponse(t, resp.Code, resp.Body.String())
		op = decodeJSONMap(t, resp)["operation_id"].(string)
		a.requireDisplay(t, app, "scan", "Album A")
		a.requireNoLayer(t, app, "manual")
		b.requireDisplay(t, app, "manual", "我改过的 A")
	})
	t.Run("revert", func(t *testing.T) {
		resp := app.request(t, http.MethodPost, revertPath(op), nil, &f.admin, idempotencyHeader(uuid.New()))
		requireProjectionResponse(t, resp.Code, resp.Body.String())
		a.requireDisplay(t, app, "manual", "我改过的 A")
		b.requireDisplay(t, app, "scan", "Album B")
		b.requireNoLayer(t, app, "manual")
	})
}

func TestPostgreSQLFieldProjectionMergeTriggers(t *testing.T) {
	f := newCurationFixture(t)
	app := f.application
	track, scanned := externalTrack(t, app, f.b)
	const manual = "待合并的人工曲名"
	tf := trackCorrectionFixture{app: app, admin: f.admin}
	tf.patchTrack(t, track, 1, map[string]any{"title": setChange(manual)})
	before := projectedField{f.b, track, "title"}
	after := projectedField{f.a, track, "title"}
	before.requireDisplay(t, app, "manual", manual)
	var op string
	t.Run("merge", func(t *testing.T) {
		manualReleaseMerge(t, f, f.a, f.b)
		op = programString(t, app, `SELECT operation_id FROM release_merges WHERE target_release_id=$1 AND source_release_id=$2`, f.a, f.b)
		after.requireDisplay(t, app, "manual", manual)
		after.requireLayer(t, app, expectedFieldLayer{"scan", scanned, true, false})
		b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id=$2`, f.b, track)
	})
	t.Run("revert", func(t *testing.T) {
		f.undo(t, op)
		before.requireDisplay(t, app, "manual", manual)
		before.requireLayer(t, app, expectedFieldLayer{"scan", scanned, true, false})
		b3RequireCount(t, app, 0, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id=$2`, f.a, track)
	})
}

func TestPostgreSQLFieldProjectionGroupTriggers(t *testing.T) {
	f := newConfiguredCorrectionGroupFixture(t)
	app := f.application
	a := seedCorrectionGroupRelease(t, f, correctionGroupKey, correctionGroupArtist, "Deluxe Edition")
	b := seedCorrectionGroupRelease(t, f, correctionGroupKey, correctionGroupArtist, "Anniversary Edition")
	// 两版扫描名均不同于模型入口名，撤销时可观测程序层是否恢复。
	a.title = "独立现场名称 (Deluxe Edition)"
	b.title = "独立选集名称 (Anniversary Edition)"
	for _, r := range []correctionGroupRelease{a, b} {
		mustExec(t, app, `UPDATE releases SET title=$2 WHERE id=$1`, r.id, r.title)
	}
	t.Run("join", func(t *testing.T) {
		completeCorrectionGroupPair(t, f, a, b)
		requireCorrectionGroup(t, f, b, a.group)
		for _, r := range []correctionGroupRelease{a, b} {
			projectedField{r.id, "", "album_title"}.requireLayer(t, app, expectedFieldLayer{"model", correctionGroupKey, true, true})
			projectedField{r.id, "", "title"}.requireDisplay(t, app, "scan", r.title)
		}
	})
	t.Run("revert", func(t *testing.T) {
		f.undo(t, correctionGroupMoveID(t, f, b))
		requireCorrectionGroup(t, f, b, b.group)
		for i, r := range []correctionGroupRelease{a, b} {
			projected := projectedField{r.id, "", "album_title"}
			projected.requireNoLayer(t, app, "model")
			projected.requireLayer(t, app, expectedFieldLayer{"program", []string{"独立现场名称", "独立选集名称"}[i], true, true})
			projectedField{r.id, "", "title"}.requireDisplay(t, app, "scan", r.title)
		}
	})
}

func TestPostgreSQLFieldProjectionArtworkAndLyrics(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	track := projectionTrack(t, app, f.a)
	t.Run("external_artwork", func(t *testing.T) {
		req := externalArtworkRequest(f.a)
		stored, _ := externalArtworkFile(t, app, req.Data)
		op := applyExternalArtwork(t, f.writer, req)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL
			AND field='artwork' AND layer='external' AND source='coverartarchive' AND value->>'ref'=$2 AND valid AND shown AND operation_id=$3`, f.a, stored.Key, op)
		f.undo(t, op)
		projectedField{f.a, "", "artwork"}.requireNoLayer(t, app, "external")
	})
	t.Run("scanned_artwork", func(t *testing.T) {
		req := externalArtworkRequest(f.a)
		store := artwork.NewStore(app.dataDirectory)
		stored, _ := externalArtworkFile(t, app, req.Data)
		requireCurationOK(t, store.SaveWithFeedback(t.Context(), app.database, f.a, req.Data, "embedded", nil))
		b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_field_layers WHERE release_id=$1 AND track_id IS NULL
			AND field='artwork' AND layer='scan' AND value->>'ref'=$2 AND valid AND shown`, f.a, stored.Key)
		requireCurationOK(t, store.RemoveWithFeedback(t.Context(), app.database, f.a, nil))
		projectedField{f.a, "", "artwork"}.requireNoLayer(t, app, "scan")
	})
	t.Run("external_lyrics", func(t *testing.T) {
		op := applyExternalLyrics(t, f.writer, externalLyricsRequest(track))
		field := projectedField{f.a, track, "lyrics"}
		field.requireDisplay(t, app, "external", externalNormalizedLyrics)
		f.undo(t, op)
		field.requireNoLayer(t, app, "external")
		b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND lyrics IS NULL`, track)
	})
}

func TestPostgreSQLFieldProjectionScanNameFallback(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	for _, tc := range []struct {
		reason, releaseTitle, trackTitle, artist, source string
	}{
		{"placeholder", "Unknown Album", "Ｔｒａｃｋ ０１", "未知艺人", "tag"},
		{"low_trust_source", "目录暂定专辑", "文件暂定曲名", "暂定演奏者", "display_fallback"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			release, track := seedCorrectionRelease(t, app, f.rootID, tc.reason, tc.releaseTitle)
			mustExec(t, app, `UPDATE releases SET album_artist=$2,artist=$2 WHERE id=$1`, release, tc.artist)
			mustExec(t, app, `UPDATE tracks SET title=$2,artist=$3 WHERE id=$1`, track, tc.trackTitle, tc.artist)
			mustExec(t, app, `INSERT INTO release_field_decisions(release_id,field_key,selected_value,selected_source,confidence,action,rule_id)
				VALUES($1,'title',to_jsonb($2::text),$4,'low','uncertain_apply','synthetic'),
				      ($1,'album_artist',to_jsonb($3::text),$4,'low','uncertain_apply','synthetic')`, release, tc.releaseTitle, tc.artist, tc.source)
			run := uuid.New()
			mustExec(t, app, `INSERT INTO scan_runs(id,status,started_at,finished_at) VALUES($1,'succeeded',now(),now())`, run)
			mustExec(t, app, `INSERT INTO track_observations(track_id,scan_run_id,field_name,source_kind,inferred,value)
				VALUES($1,$2,'title',$5,true,$3),($1,$2,'artist',$5,true,$4)`, track, run, tc.trackTitle, tc.artist, tc.source)
			releaseOp := f.apply(t, release, "musicbrainz", "", map[string]any{"title": "外部正式专辑", "album_artist": "外部专辑艺人"})
			trackOp, err := f.writer.ApplyTrack(t.Context(), curation.TrackRequest{
				ReleaseID: release, TrackID: track, Key: uuid.New(),
				Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成曲位"},
				Fields: map[string]catalog.CorrectionIntent{
					"title": autoIntent("外部正式曲名"), "artist": autoIntent("外部曲目艺人"),
				},
			})
			requireCurationOK(t, err)
			fields := []struct {
				field             projectedField
				scanned, external string
			}{
				{projectedField{release, "", "title"}, tc.releaseTitle, "外部正式专辑"},
				{projectedField{release, "", "album_artist"}, tc.artist, "外部专辑艺人"},
				{projectedField{release, track, "title"}, tc.trackTitle, "外部正式曲名"},
				{projectedField{release, track, "artist"}, tc.artist, "外部曲目艺人"},
			}
			assertReason := func(t *testing.T, field projectedField) {
				t.Helper()
				got := programString(t, app, `SELECT coalesce(evidence->>'fallback_reason','') FROM catalog_field_layers
					WHERE release_id=$1 AND track_id IS NOT DISTINCT FROM nullif($2,'')::uuid AND field=$3 AND layer='scan'`,
					field.release, field.track, field.field)
				if got != tc.reason {
					t.Errorf("%+v 的扫描出处原因为 %q，期望 %q", field, got, tc.reason)
				}
			}
			for _, field := range fields {
				field.field.requireDisplay(t, app, "external", field.external)
				field.field.requireLayer(t, app, expectedFieldLayer{"scan", field.scanned, true, false})
				assertReason(t, field.field)
			}
			f.undo(t, trackOp.OperationID)
			f.undo(t, releaseOp)
			for _, field := range fields {
				field.field.requireDisplay(t, app, "scan", field.scanned)
				assertReason(t, field.field)
			}
		})
	}
}

func TestPostgreSQLFieldProjectionScanDatePrecisionFallback(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	app := f.application
	_, remote := f.tagged(t)
	const scanned, external = "2014-01", "2014-01-19"
	remote.Date = external
	f.source.releases[remote.ID] = remote
	mustExec(t, app, `INSERT INTO release_scan_values(release_id,field,value)
		VALUES($1,'release_date',to_jsonb($2::text))`, f.a, scanned)
	mustExec(t, app, `INSERT INTO external_snapshots(source,entity_type,entity_id,request,body,fetched_at)
		VALUES('musicbrainz','release',$1,'/synthetic',jsonb_build_object('id',$1::text,'date',$2::text),now())`, remote.ID, external)
	field := projectedField{f.a, "", "release_date"}
	releasePath := "/api/v1/releases/" + f.a
	refreshFixtureLayers(t, app, f.a)
	field.requireLayer(t, app, expectedFieldLayer{"scan", scanned, true, true})
	var before catalog.ReleaseDetail
	getJSON(t, app, &f.ordinary, releasePath, &before)
	if before.ReleaseDate == nil || *before.ReleaseDate != scanned {
		t.Errorf("匹配前发行详情应显示扫描日期 %q，实际 %+v", scanned, before.ReleaseDates)
	}

	f.run(t)
	f.assertRelease(t, f.a, "matched", "tag_id")
	field.requireLayer(t, app, expectedFieldLayer{"external", external, true, true})
	field.requireLayer(t, app, expectedFieldLayer{"scan", scanned, true, false})
	b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_field_layers
		WHERE release_id=$1 AND track_id IS NULL AND field='release_date' AND layer='scan' AND evidence->>'fallback_reason'='less_precise'`, f.a)

	var detail catalog.ReleaseDetail
	getJSON(t, app, &f.ordinary, releasePath, &detail)
	if detail.ReleaseDate == nil || *detail.ReleaseDate != external {
		t.Errorf("匹配后发行详情应显示外部日期 %q，实际 %+v", external, detail.ReleaseDates)
	}
	var hasProvenance bool
	for _, value := range detail.Provenance {
		if value.Field != "release_date" || value.TrackID != "" {
			continue
		}
		hasProvenance = true
		if value.Layer != "external" || string(value.Value) != `"2014-01-19"` || len(value.Overridden) != 1 {
			t.Fatalf("发行日期应显示外部值并保留扫描来历：%+v", value)
		}
		scan := value.Overridden[0]
		if scan.Layer != "scan" || string(scan.Value) != `"2014-01"` || !scan.Valid || scan.Reason != "less_precise" {
			t.Errorf("扫描日期来历应保留精度回退原因：%+v", scan)
		}
	}
	if !hasProvenance {
		t.Error("发行详情缺少日期来历")
	}

	var evidence catalog.ReleaseEvidence
	getJSON(t, app, &f.admin, releasePath+"/evidence", &evidence)
	for _, row := range evidence.Fields {
		if row.Field == "release_date" && row.TrackID == "" && row.Layer == "scan" {
			if !row.Valid || row.Shown || row.Reason != "less_precise" {
				t.Errorf("扫描日期证据应保留精度回退原因：%+v", row)
			}
			return
		}
	}
	t.Error("发行证据缺少扫描日期行")
}

func TestPostgreSQLFieldProjectionReaders(t *testing.T) {
	app := newSubsonicTestApplication(t)
	admin := setupSubsonicAdmin(t, app)
	setSubsonicEnabled(t, app, &admin, true)
	root := createLibraryDirectory(t, app, "projection-readers")
	writeSyntheticTrack(t, filepath.Join(root, "album", "01.flac"), 61, "TITLE=扫描读方曲目",
		"ARTIST=扫描读方艺人", "ALBUM=扫描读方专辑 (Deluxe Edition)", "ALBUMARTIST=扫描读方艺人", "TRACKNUMBER=1")
	createRoot(t, app, admin, root, uuid.New())
	runScan(t, app, &admin)
	release := programString(t, app, `SELECT id FROM releases WHERE title='扫描读方专辑 (Deluxe Edition)'`)
	group := programString(t, app, `SELECT group_id FROM releases WHERE id=$1`, release)
	track := projectionTrack(t, app, release)
	const title = "归档后的共用专辑名称"
	const artist = "共用专辑艺人"
	const song = "归档后的共用曲目名称"
	const performer = "共用曲目艺人"
	check := func(t *testing.T, field, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %q，期望 %q", field, got, want)
		}
	}
	publishSearch(t, app)
	t.Run("subsonic_program_album_title", func(t *testing.T) {
		var detail catalog.ReleaseDetail
		getJSON(t, app, &admin, "/api/v1/releases/"+release, &detail)
		check(t, "页面专辑显示名", detail.AlbumTitle, "扫描读方专辑")
		f := &subsonicBrowseFixture{app: app, admin: admin}
		t.Run("getAlbum", func(t *testing.T) {
			a := subsonicBrowseResult[protocol.Album](t, f, "json", "getAlbum", "album", "id", group)
			check(t, "专辑名称", a.Name, detail.AlbumTitle)
		})
		t.Run("getSong", func(t *testing.T) {
			s := subsonicBrowseResult[protocol.Song](t, f, "json", "getSong", "song", "id", track)
			check(t, "曲目所属专辑", s.Album, detail.AlbumTitle)
		})
	})
	f := operationsEnvironment{&groupEnvironment{application: app, admin: admin}}
	f.correct(t, release, 1, map[string]any{"title": setChange(title), "album_artist": setChange(artist)})
	tf := trackCorrectionFixture{app: app, admin: admin}
	tf.patchTrack(t, track, 1, map[string]any{"title": setChange(song), "artist": setChange(performer)})
	t.Run("web", func(t *testing.T) {
		var list releaseListResponse
		getJSON(t, app, &admin, "/api/v1/releases", &list)
		var detail catalog.ReleaseDetail
		getJSON(t, app, &admin, "/api/v1/releases/"+release, &detail)
		if len(list.Items) != 1 || list.Items[0].ID != release || len(detail.Media) != 1 || len(detail.Media[0].Tracks) != 1 {
			t.Fatalf("列表或详情缺少合成发行与曲目：%+v，%+v", list.Items, detail.Media)
		}
		for i, summary := range []catalog.ReleaseSummary{list.Items[0], detail.ReleaseSummary} {
			check(t, []string{"列表标题", "详情标题"}[i], summary.Title, title)
			check(t, []string{"列表艺人", "详情艺人"}[i], summary.Artist, artist)
		}
		check(t, "详情曲名", detail.Media[0].Tracks[0].Title, song)
		check(t, "详情曲目艺人", detail.Media[0].Tracks[0].Artist, performer)
	})
	t.Run("search", func(t *testing.T) {
		a := requireSearchAlbums(t, app, &admin, title, group).Items[0].Group.Representative
		tr := requireSearchTracks(t, app, &admin, song, track).Items[0]
		check(t, "专辑标题", a.Title, title)
		check(t, "专辑艺人", a.Artist, artist)
		check(t, "曲名", tr.Title, song)
		check(t, "曲目艺人", tr.Artist, performer)
	})
	t.Run("track_summary", func(t *testing.T) {
		summaries, err := catalog.NewStore(app.database).LoadTrackSummaries(t.Context(), []string{track})
		requireCurationOK(t, err)
		check(t, "曲目摘要曲名", summaries[track].Title, song)
		check(t, "曲目摘要所属发行", summaries[track].Release.Title, title)
	})
	t.Run("subsonic", func(t *testing.T) {
		f := &subsonicBrowseFixture{app: app, admin: admin}
		t.Run("getAlbum", func(t *testing.T) {
			a := subsonicBrowseResult[protocol.Album](t, f, "json", "getAlbum", "album", "id", group)
			check(t, "专辑名称", a.Name, title)
			check(t, "专辑艺人", a.Artist, artist)
			if len(a.Songs) != 1 {
				t.Fatalf("专辑曲目为 %+v，期望一首", a.Songs)
			}
			check(t, "专辑内曲名", a.Songs[0].Title, song)
		})
		t.Run("getSong", func(t *testing.T) {
			s := subsonicBrowseResult[protocol.Song](t, f, "json", "getSong", "song", "id", track)
			check(t, "曲目所属专辑", s.Album, title)
			check(t, "曲名", s.Title, song)
			check(t, "曲目艺人", s.Artist, performer)
		})
	})
	t.Run("steward", func(t *testing.T) {
		registry := tool.NewRegistry()
		for _, def := range catalogtools.StewardTools(catalog.NewStore(app.database), governance.NewStore(app.database)) {
			requireCurationOK(t, registry.Register(def))
		}
		result, err := registry.Invoke(t.Context(), tool.Caller{User: identity.User{ID: admin.id, Role: "admin"}}, "get_release", json.RawMessage(`{"id":"`+release+`"}`))
		requireCurationOK(t, err)
		var detail catalog.ReleaseDetail
		requireCurationOK(t, json.Unmarshal(result.Output, &detail))
		if detail.ID != release || len(detail.Media) != 1 || len(detail.Media[0].Tracks) != 1 {
			t.Fatalf("管家发行详情缺少发行或曲目：%s", result.Output)
		}
		check(t, "发行标题", detail.Title, title)
		check(t, "发行艺人", detail.Artist, artist)
		check(t, "曲名", detail.Media[0].Tracks[0].Title, song)
		check(t, "曲目艺人", detail.Media[0].Tracks[0].Artist, performer)
	})
}
