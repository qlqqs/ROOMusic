package app

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

type albumTitleFields struct {
	title, albumTitle, edition string
	albumTypes                 []string
}

func requireAlbumTitleFields(t *testing.T, endpoint, id string, got catalog.ReleaseSummary, want albumTitleFields) {
	t.Helper()
	if got.ID != id || got.Title != want.title || got.AlbumTitle != want.albumTitle {
		t.Errorf("%s 返回 id=%s title=%q album_title=%q，期望 id=%s title=%q album_title=%q",
			endpoint, got.ID, got.Title, got.AlbumTitle, id, want.title, want.albumTitle)
	}
	if got.Edition == nil {
		if want.edition != "" {
			t.Errorf("%s 返回 edition=null，期望 %q", endpoint, want.edition)
		}
	} else if want.edition == "" || *got.Edition != want.edition {
		t.Errorf("%s 返回 edition=%q，期望版本说明 %q", endpoint, *got.Edition, want.edition)
	}
	if got.AlbumTypes == nil || !slices.Equal(got.AlbumTypes, want.albumTypes) {
		t.Errorf("%s 返回 album_types=%#v，期望数组 %q", endpoint, got.AlbumTypes, want.albumTypes)
	}
}

func requireAlbumTitleRelease(t *testing.T, f *curationFixture, id string, want albumTitleFields) {
	t.Helper()
	const endpoint = "/api/v1/releases"
	var list releaseListResponse
	getJSON(t, f.application, &f.ordinary, endpoint, &list)
	index := slices.IndexFunc(list.Items, func(item catalog.ReleaseSummary) bool { return item.ID == id })
	if index < 0 {
		t.Errorf("%s 未返回发行 %s", endpoint, id)
	} else {
		requireAlbumTitleFields(t, endpoint, id, list.Items[index], want)
	}

	var detail catalog.ReleaseDetail
	getJSON(t, f.application, &f.ordinary, endpoint+"/"+id, &detail)
	requireAlbumTitleFields(t, endpoint+"/"+id, id, detail.ReleaseSummary, want)
}

func albumTitleRepresentative(t *testing.T, f *curationFixture, groupID string) catalog.ReleaseGroupSummary {
	t.Helper()
	var list releaseGroupListResponse
	getJSON(t, f.application, &f.ordinary, "/api/v1/release-groups", &list)
	for _, entry := range list.Items {
		if entry.ID == groupID {
			return entry
		}
	}
	t.Fatalf("入口列表未返回入口 %s", groupID)
	return catalog.ReleaseGroupSummary{}
}

func TestPostgreSQLAlbumTitleModelCorrectionAndWithdrawal(t *testing.T) {
	f := newConfiguredCorrectionGroupFixture(t)
	const (
		modelEdition = "Piano Session II"
		directory    = modelEdition + "/合成专辑"
		singleTitle  = "给你的歌 (Piano Session II) - Single"
		epTitle      = "雾中的歌 (Instrumental Edition) - EP"
	)
	single, _ := seedCorrectionRelease(t, f.application, f.rootID, directory, singleTitle)
	ep, _ := seedCorrectionRelease(t, f.application, f.rootID, directory, epTitle)
	mustExec(t, f.application, `UPDATE releases SET album_types=ARRAY['Single'] WHERE id=$1`, single)

	projectCorrections(t, f.application, single, ep)
	run, item := claimCorrection(t, f.writer)
	segment := 0
	source := curation.FillCitation{Directory: directory, Segment: &segment, Quote: modelEdition}
	completeCorrection(t, f, run, f.batch(t, "model"), item,
		curation.FillField{Target: single, Field: "edition", Value: modelEdition, Source: source},
		curation.FillField{Target: ep, Field: "edition", Value: modelEdition, Source: source},
	)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE status='done' AND operation_id IS NOT NULL AND release_ids @> ARRAY[$1::uuid,$2::uuid]`, single, ep)

	singleWant := albumTitleFields{singleTitle, "给你的歌", modelEdition, []string{"Single"}}
	requireAlbumTitleRelease(t, f, single, singleWant)
	groupID, _, _ := f.state(t, single)
	representative := albumTitleRepresentative(t, f, groupID).Representative
	requireAlbumTitleFields(t, "/api/v1/release-groups representative", single, representative, singleWant)
	requireAlbumTitleRelease(t, f, ep, albumTitleFields{epTitle, epTitle, modelEdition, nil})

	response := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "all"}))
	if response["reverted"] != float64(1) || len(response["skipped"].([]any)) != 0 {
		t.Fatalf("期望撤销共享范围的一次模型修正操作，实际 %v", response)
	}
	requireAlbumTitleRelease(t, f, single, albumTitleFields{singleTitle, "给你的歌 (Piano Session II)", "", []string{"Single"}})
	requireAlbumTitleRelease(t, f, ep, albumTitleFields{epTitle, "雾中的歌", "Instrumental Edition", []string{"EP"}})
}

func TestPostgreSQLAlbumTitleCompletedWithoutEdition(t *testing.T) {
	f := newConfiguredCorrectionGroupFixture(t)
	const title = "潮线以北 (Instrumental Edition) - EP"
	id, _ := seedCorrectionRelease(t, f.application, f.rootID, "合成潮线专辑", title)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids @> ARRAY[$1::uuid]`, id)
	requireAlbumTitleRelease(t, f, id, albumTitleFields{title, "潮线以北", "Instrumental Edition", []string{"EP"}})

	evidence, err := f.writer.LoadCurationEvidence(t.Context(), []string{id})
	requireCurationOK(t, err)
	entry, ok := evidence[id]
	if !ok {
		t.Fatal("识别输入缺少合成发行")
	}
	if entry.Edition != "" {
		t.Errorf("展示兜底进入了识别输入，edition=%q", entry.Edition)
	}

	projectCorrections(t, f.application, id)
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f, run, f.batch(t, "model"), item)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes
		WHERE status='done' AND operation_id IS NULL AND release_ids=ARRAY[$1::uuid]`, id)
	requireAlbumTitleRelease(t, f, id, albumTitleFields{title, title, "", nil})
}

func TestPostgreSQLAlbumTitleModelGroupAndManualTitle(t *testing.T) {
	f := newConfiguredCorrectionGroupFixture(t)
	const groupTitle = "纸屿来信"
	seed := func(edition, title string) correctionGroupRelease {
		t.Helper()
		id, track := seedCorrectionRelease(t, f.application, f.rootID, edition+"/"+groupTitle, title)
		mustExec(t, f.application, `UPDATE releases SET album_artist=$2 WHERE id=$1`, id, correctionGroupArtist)
		groupID, _, _ := f.state(t, id)
		return correctionGroupRelease{id, groupID, track, groupTitle, edition, title}
	}
	a := seed("Deluxe Edition", "纸屿来信现场 (Deluxe Edition)")
	b := seed("Anniversary Edition", "纸屿来信选集 (Anniversary Edition)")
	completeCorrectionGroupPair(t, f, a, b)

	groupID, _, _ := f.state(t, a.id)
	requireCorrectionGroup(t, f, b, groupID)
	entry := albumTitleRepresentative(t, f, groupID)
	if entry.ReleaseCount != 2 {
		t.Fatalf("模型归组入口的发行数为 %d，期望 2", entry.ReleaseCount)
	}
	representative, ok := map[string]correctionGroupRelease{a.id: a, b.id: b}[entry.Representative.ID]
	if !ok {
		t.Fatalf("模型归组入口的代表发行 %s 不在合成发行中", entry.Representative.ID)
	}
	if entry.Representative.GroupTitle == nil || *entry.Representative.GroupTitle != groupTitle {
		t.Errorf("模型归组入口缺少 group_title=%q，实际 %+v", groupTitle, entry.Representative)
	}
	requireAlbumTitleFields(t, "/api/v1/release-groups representative", representative.id, entry.Representative,
		albumTitleFields{representative.title, groupTitle, representative.edition, nil})

	_, revision, _ := f.state(t, representative.id)
	manualTitle := "人工专辑名 (" + representative.edition + ")"
	f.correct(t, representative.id, int(revision), map[string]any{"title": setChange(manualTitle)})
	requireAlbumTitleRelease(t, f, representative.id, albumTitleFields{manualTitle, manualTitle, representative.edition, nil})
}
