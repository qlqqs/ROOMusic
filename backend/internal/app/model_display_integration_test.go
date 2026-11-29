package app

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func applyMusicBrainzGroupType(t *testing.T, f *curationFixture, release string) {
	t.Helper()
	group, _, _ := f.state(t, release)
	link := curationCLink("release_group", group, uuid.New())
	match := curationCApplyLinks(t, f, curationCLinkRequest(release, "", link))
	applied, err := f.writer.Apply(t.Context(), curation.Request{
		ReleaseID: release,
		Key:       uuid.New(),

		Source: curation.Source{
			Kind: "source", Provider: "musicbrainz", WriterLevel: catalog.LevelProgramExternal,
			Basis: "MusicBrainz 发行组类型", MatchOperationID: match.OperationID,
		},
		Fields: map[string]catalog.CorrectionIntent{"album_type": autoIntent([]string{"Album", "Live"})},
	})
	requireCurationOK(t, err)
	if !uuid.Valid(applied.OperationID) || !slices.Equal(applied.Written, []string{"album_type"}) {
		t.Fatalf("MusicBrainz 发行组类型未写入：%+v", applied)
	}
}

func TestPostgreSQLModelDisplayAlbumTypePriority(t *testing.T) {
	f := newConfiguredCorrectionGroupFixture(t)
	const (
		directory = "合成类型目录 (Broadcast)"
		pathTitle = "路径专辑 - EP"
		tagTitle  = "标签专辑"
	)
	pathRelease, _ := seedCorrectionRelease(t, f.application, f.rootID, directory, pathTitle)
	tagRelease, track := seedCorrectionRelease(t, f.application, f.rootID, directory, tagTitle)
	checkPath := func(t *testing.T, want ...string) {
		t.Helper()
		requireAlbumTitleRelease(t, f, pathRelease, albumTitleFields{title: pathTitle, albumTitle: pathTitle, albumTypes: want})
	}
	checkTag := func(t *testing.T, want ...string) {
		t.Helper()
		requireAlbumTitleRelease(t, f, tagRelease, albumTitleFields{title: tagTitle, albumTitle: tagTitle, albumTypes: want})
	}

	requireAlbumTitleRelease(t, f, pathRelease,
		albumTitleFields{title: pathTitle, albumTitle: "路径专辑", albumTypes: []string{"EP"}})

	applyMusicBrainzGroupType(t, f, pathRelease)
	applyMusicBrainzGroupType(t, f, tagRelease)
	checkPath(t, "Album", "Live")
	checkTag(t, "Album", "Live")

	mustExec(t, f.application, `UPDATE releases SET album_types=ARRAY['Single'] WHERE id IN ($1,$2)`, pathRelease, tagRelease)
	refreshFixtureLayers(t, f.application, pathRelease, tagRelease)
	checkPath(t, "Single")
	checkTag(t, "Single")
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"comments":[{"key":"COMMENT","value":"Other"}]}' WHERE id=$1`, track)

	projectCorrections(t, f.application, pathRelease, tagRelease)
	run, item := claimCorrection(t, f.writer)
	var tagFile string
	for _, release := range item.Releases {
		if release.ID == tagRelease && len(release.Files) == 1 {
			tagFile = release.Files[0].ID
		}
	}
	if tagFile == "" {
		t.Fatal("模型范围缺少标签发行的文件出处")
	}
	segment := 0
	completeCorrection(t, f, run, f.batch(t, "model"), item,
		curation.FillField{Target: pathRelease, Field: "album_type", Value: "Broadcast",
			Source: curation.FillCitation{Directory: directory, Segment: &segment, Quote: directory}},
		curation.FillField{Target: tagRelease, Field: "album_type", Value: "Other",
			Source: curation.FillCitation{File: tagFile, Tag: "COMMENT", Quote: "Other"}},
	)
	checkPath(t, "Broadcast")
	checkTag(t, "Other")

	// 模型核对每个发行字段只接受一条建议。补入一条序号较新的路径值，验证显示同时遇到两种引文时先选标签。
	mustExec(t, f.application, `INSERT INTO curation_correction_values
		(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id,scan_basis)
		SELECT directory_key,source_digest,$2,field,before_value,value,sources,operation_id,scan_basis
		FROM curation_correction_values WHERE release_id=$1 AND field='album_type' AND withdrawn_by IS NULL`, pathRelease, tagRelease)
	refreshFixtureLayers(t, f.application, tagRelease)
	checkTag(t, "Other")

	_, revision, _ := f.state(t, tagRelease)
	_, next := f.correct(t, tagRelease, int(revision), map[string]any{"album_types": setChange([]string{"EP"})})
	checkTag(t, "EP")
	f.correct(t, tagRelease, next, map[string]any{"album_types": clearChange})
	checkTag(t, "Other")
}

func TestPostgreSQLModelDisplayMediumTitleAndWithdrawal(t *testing.T) {
	f := newConfiguredCorrectionGroupFixture(t)
	const (
		vinylDir   = "黑胶目录 (Vinyl)"
		vinylTitle = "X - Single"
		webDir     = "下载目录 (WEB-DL)"
		webTitle   = "合成网页发行"
	)
	vinyl, track := seedCorrectionRelease(t, f.application, f.rootID, vinylDir, vinylTitle)
	web, _ := seedCorrectionRelease(t, f.application, f.rootID, webDir, webTitle)
	mustExec(t, f.application, `UPDATE releases SET source_type='cd',album_types=ARRAY['Album'] WHERE id=$1`, vinyl)
	mustExec(t, f.application, `UPDATE releases SET media_type='web',source_type='sacd' WHERE id=$1`, web)
	mustExec(t, f.application, `UPDATE tracks SET scan_tags='{"comments":[{"key":"COMMENT","value":"X - Single"}]}' WHERE id=$1`, track)

	refreshFixtureLayers(t, f.application, vinyl, web)
	check := func(t *testing.T, id string, want albumTitleFields, mediaType *string, sourceType string) {
		t.Helper()
		const endpoint = "/api/v1/releases"
		checkFields := func(endpoint string, got catalog.ReleaseSummary) {
			t.Helper()
			requireAlbumTitleFields(t, endpoint, id, got, want)
			switch {
			case got.MediaType == nil && mediaType != nil:
				t.Errorf("%s 返回 media_type=null，期望 %q", endpoint, *mediaType)
			case got.MediaType != nil && mediaType == nil:
				t.Errorf("%s 返回 media_type=%q，期望 null", endpoint, *got.MediaType)
			case got.MediaType != nil && *got.MediaType != *mediaType:
				t.Errorf("%s 返回 media_type=%q，期望 %q", endpoint, *got.MediaType, *mediaType)
			}
			if got.SourceType == nil {
				t.Errorf("%s 返回 source_type=null，期望 %q", endpoint, sourceType)
			} else if *got.SourceType != sourceType {
				t.Errorf("%s 返回 source_type=%q，期望 %q", endpoint, *got.SourceType, sourceType)
			}
		}
		var list releaseListResponse
		getJSON(t, f.application, &f.ordinary, endpoint, &list)
		index := slices.IndexFunc(list.Items, func(item catalog.ReleaseSummary) bool { return item.ID == id })
		if index < 0 {
			t.Errorf("%s 未返回发行 %s", endpoint, id)
		} else {
			checkFields(endpoint, list.Items[index])
		}
		var detail catalog.ReleaseDetail
		getJSON(t, f.application, &f.ordinary, endpoint+"/"+id, &detail)
		checkFields(endpoint+"/"+id, detail.ReleaseSummary)
	}

	vinylScan := albumTitleFields{title: vinylTitle, albumTitle: vinylTitle, albumTypes: []string{"Album"}}
	webScan := albumTitleFields{title: webTitle, albumTitle: webTitle}
	webMedia, vinylMedia := "web", "vinyl"
	check(t, vinyl, vinylScan, nil, "cd")
	check(t, web, webScan, &webMedia, "sacd")

	batch := f.batch(t, "model")
	segment := 0
	projectCorrections(t, f.application, vinyl)
	run, item := claimCorrection(t, f.writer)
	if len(item.Releases) != 1 || item.Releases[0].ID != vinyl || len(item.Releases[0].Files) != 1 {
		t.Fatalf("黑胶修正范围应只包含一张发行的一份出处，实际 %+v", item.Releases)
	}
	completeCorrection(t, f, run, batch, item,
		curation.FillField{Target: vinyl, Field: "medium", Value: "Vinyl",
			Source: curation.FillCitation{Directory: vinylDir, Segment: &segment, Quote: vinylDir}},
		curation.FillField{Target: vinyl, Field: "album_type", Value: "Single",
			Source: curation.FillCitation{File: item.Releases[0].Files[0].ID, Tag: "COMMENT", Quote: vinylTitle}},
	)
	projectCorrections(t, f.application, web)
	run, item = claimCorrection(t, f.writer)
	completeCorrection(t, f, run, batch, item,
		curation.FillField{Target: web, Field: "medium", Value: "WEB-DL",
			Source: curation.FillCitation{Directory: webDir, Segment: &segment, Quote: webDir}},
	)
	b3RequireCount(t, f.application, 2, `SELECT count(*) FROM curation_correction_scopes
		WHERE status='done' AND operation_id IS NOT NULL AND release_ids && ARRAY[$1::uuid,$2::uuid]`, vinyl, web)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values
		WHERE release_id=$1 AND field='medium' AND value='WEB-DL' AND withdrawn_by IS NULL AND EXISTS(SELECT FROM catalog_field_layers f WHERE f.operation_id=curation_correction_values.operation_id AND f.field='media_type' AND f.shown AND f.value=to_jsonb('web'::text))`, web)

	check(t, vinyl, albumTitleFields{title: vinylTitle, albumTitle: "X", albumTypes: []string{"Single"}}, &vinylMedia, "cd")
	check(t, web, webScan, &webMedia, "sacd")

	evidence, err := catalog.LoadCurationEvidence(t.Context(), f.application.database, []string{vinyl, web})
	requireCurationOK(t, err)
	for _, tc := range []struct{ id, media, scan string }{{vinyl, "vinyl", ""}, {web, "web", "web"}} {
		got, ok := evidence[tc.id]
		if !ok || got.MediaType != tc.media || got.ScanMediaType != tc.scan {
			t.Errorf("发行 %s 的识别介质 %q、扫描介质 %q（存在=%t），期望 %q、%q", tc.id, got.MediaType, got.ScanMediaType, ok, tc.media, tc.scan)
		}
	}

	response := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "all"}))
	if response["reverted"] != float64(2) || len(response["skipped"].([]any)) != 0 {
		t.Fatalf("期望整批撤销两个模型修正范围，实际 %v", response)
	}
	check(t, vinyl, vinylScan, nil, "cd")
	check(t, web, webScan, &webMedia, "sacd")
}
