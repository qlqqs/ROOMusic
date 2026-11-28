package app

import (
	"encoding/json"
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/operations"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const correctionGroupKey = "潮汐信箱"
const correctionGroupArtist = "合成专辑艺人"

type correctionGroupRelease struct {
	id, group, track, key, edition, title string
}

func seedCorrectionGroupRelease(t *testing.T, f *curationFixture, key, artist, edition string) correctionGroupRelease {
	t.Helper()
	title := key + " (" + edition + ")"
	id, track := seedCorrectionRelease(t, f.application, f.rootID, edition+"/"+key, title)
	mustExec(t, f.application, `UPDATE releases SET album_artist=$2 WHERE id=$1`, id, artist)
	group := programString(t, f.application, `SELECT group_id FROM releases WHERE id=$1`, id)
	return correctionGroupRelease{id, group, track, key, edition, title}
}

func seedCorrectionGroupPair(t *testing.T, f *curationFixture, secondKey, secondArtist string) (correctionGroupRelease, correctionGroupRelease) {
	t.Helper()
	a := seedCorrectionGroupRelease(t, f, correctionGroupKey, correctionGroupArtist, "Deluxe Edition")
	b := seedCorrectionGroupRelease(t, f, secondKey, secondArtist, "Anniversary Edition")
	// 让本地首选入口固定为甲，从而区分 MusicBrainz 优先和本地排序。
	mustExec(t, f.application, `UPDATE releases SET created_at='2025-01-01T00:00:00Z' WHERE id=$1`, a.id)
	return a, b
}

func configureCorrectionGroupModel(t *testing.T, f *curationFixture) {
	t.Helper()
	model := "mock-model"
	_, err := f.writer.UpdateModelSettings(t.Context(), f.admin.id, nil, nil, curation.ModelSettingsPatch{Model: &model})
	requireCurationOK(t, err)
}

func newConfiguredCorrectionGroupFixture(t *testing.T) *curationFixture {
	t.Helper()
	f := newCurationFixture(t)
	f.enable(t)
	configureCorrectionGroupModel(t, f)
	return f
}

func completeCorrectionGroup(t *testing.T, f *curationFixture, batch string, r correctionGroupRelease) {
	t.Helper()
	projectCorrections(t, f.application, r.id)
	run, item := claimCorrection(t, f.writer)
	if len(item.Releases) != 1 || item.Releases[0].ID != r.id || len(item.Releases[0].Files) != 1 {
		t.Fatalf("修正范围应仅含发行 %s 的一份出处，实际 %+v", r.id, item.Releases)
	}
	file := item.Releases[0].Files[0]
	directory := path.Dir(file.Path)
	keySegment, editionSegment := strings.Count(directory, "/"), 0
	fields := []curation.FillField{
		{Target: directory, Field: "group", Value: r.key, Source: curation.FillCitation{Directory: directory, Segment: &keySegment, Quote: r.key}},
		{Target: r.id, Field: "edition", Value: r.edition, Source: curation.FillCitation{Directory: directory, Segment: &editionSegment, Quote: r.edition}},
	}
	completeCorrection(t, f, run, batch, item, fields...)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_release_group_keys WHERE release_id=$1 AND group_key=$2`, r.id, r.key)
}

func completeCorrectionGroupPair(t *testing.T, f *curationFixture, a, b correctionGroupRelease) string {
	t.Helper()
	batch := f.batch(t, "model")
	completeCorrectionGroup(t, f, batch, a)
	completeCorrectionGroup(t, f, batch, b)
	return batch
}

func matchCorrectionGroupMusicBrainz(t *testing.T, f *curationFixture, batch string, r correctionGroupRelease, remote string) curation.LinkRequest {
	t.Helper()
	release := curationCLink("release", r.id, uuid.New())
	release.ExternalGroupID = remote
	req := curationCLinkRequest(r.id, batch, release, curationCLink("release_group", r.group, remote))
	curationCApplyLinks(t, f, req)
	return req
}

func requireCorrectionGroup(t *testing.T, f *curationFixture, r correctionGroupRelease, group string) int {
	t.Helper()
	got, revision, _ := f.state(t, r.id)
	if got != group {
		t.Fatalf("%q 所属入口为 %s，期望 %s", r.title, got, group)
	}
	return int(revision)
}

func correctionGroupMoveID(t *testing.T, f *curationFixture, r correctionGroupRelease) string {
	t.Helper()
	return programString(t, f.application, `SELECT id FROM operations WHERE target_id=$1 AND operation_type='release_group_change' AND origin->>'provider'='model_correction'`, r.id)
}

type correctionGroupReleaseJSON struct {
	ID         string          `json:"id"`
	Title      string          `json:"title"`
	GroupTitle json.RawMessage `json:"group_title"`
	Edition    json.RawMessage `json:"edition"`
}

func requireCorrectionGroupReleaseJSON(t *testing.T, got correctionGroupReleaseJSON, want correctionGroupRelease, groupTitle string) {
	t.Helper()
	titleJSON, err := json.Marshal(groupTitle)
	requireCurationOK(t, err)
	editionJSON, err := json.Marshal(want.edition)
	requireCurationOK(t, err)
	if got.ID != want.id || got.Title != want.title || string(got.GroupTitle) != string(titleJSON) || string(got.Edition) != string(editionJSON) {
		t.Errorf("发行接口返回 id=%s title=%q group_title=%s edition=%s，期望 id=%s title=%q group_title=%s edition=%s",
			got.ID, got.Title, got.GroupTitle, got.Edition, want.id, want.title, titleJSON, editionJSON)
	}
}

func TestPostgreSQLCorrectionGroupsEditionReadback(t *testing.T) {
	f := newConfiguredCorrectionGroupFixture(t)
	a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
	completeCorrectionGroupPair(t, f, a, b)
	requireCorrectionGroup(t, f, a, a.group)
	requireCorrectionGroup(t, f, b, a.group)

	var groups struct {
		Items []struct {
			ID             string                     `json:"id"`
			Representative correctionGroupReleaseJSON `json:"representative"`
		} `json:"items"`
		Pagination struct{ Total int } `json:"pagination"`
	}
	getJSON(t, f.application, &f.ordinary, "/api/v1/release-groups", &groups)
	if len(groups.Items) != 3 || groups.Pagination.Total != 3 {
		t.Fatalf("专辑入口应为两个原有入口和一个合并入口，实际 %+v", groups)
	}
	var representative correctionGroupReleaseJSON
	for _, group := range groups.Items {
		if group.ID == a.group {
			representative = group.Representative
		}
	}
	byID := map[string]correctionGroupRelease{a.id: a, b.id: b}
	rep, ok := byID[representative.ID]
	if !ok {
		t.Fatalf("列表未返回合并入口的代表版本 %+v", representative)
	}
	requireCorrectionGroupReleaseJSON(t, representative, rep, correctionGroupKey)
	oldEntry := f.application.request(t, http.MethodGet, "/api/v1/release-groups/"+b.group, nil, &f.ordinary, nil)
	requireAPIError(t, oldEntry, http.StatusNotFound, "not_found")

	var summaries struct{ Items []correctionGroupReleaseJSON }
	getJSON(t, f.application, &f.ordinary, "/api/v1/releases", &summaries)
	seen := map[string]bool{}
	for _, summary := range summaries.Items {
		if want, ok := byID[summary.ID]; ok {
			requireCorrectionGroupReleaseJSON(t, summary, want, correctionGroupKey)
			seen[summary.ID] = true
		}
	}
	if len(seen) != len(byID) {
		t.Fatalf("发行列表未返回合并入口的两张发行：%+v", seen)
	}

	var detail struct {
		Representative correctionGroupReleaseJSON   `json:"representative"`
		Releases       []correctionGroupReleaseJSON `json:"releases"`
	}
	getJSON(t, f.application, &f.ordinary, "/api/v1/release-groups/"+a.group, &detail)
	requireCorrectionGroupReleaseJSON(t, detail.Representative, rep, correctionGroupKey)
	if len(detail.Releases) != len(byID) {
		t.Fatalf("合并入口应包含两张发行，实际 %+v", detail.Releases)
	}
	for _, release := range detail.Releases {
		want, ok := byID[release.ID]
		if !ok {
			t.Fatalf("合并入口包含多余或重复发行 %+v", release)
		}
		delete(byID, release.ID)
		requireCorrectionGroupReleaseJSON(t, release, want, correctionGroupKey)
		var individual correctionGroupReleaseJSON
		getJSON(t, f.application, &f.ordinary, "/api/v1/releases/"+want.id, &individual)
		requireCorrectionGroupReleaseJSON(t, individual, want, correctionGroupKey)
	}
}

func TestPostgreSQLCorrectionGroupsMusicBrainzPriority(t *testing.T) {
	t.Run("matched_destination", func(t *testing.T) {
		f := newConfiguredCorrectionGroupFixture(t)
		a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
		matchCorrectionGroupMusicBrainz(t, f, f.batch(t, "program"), b, uuid.New())
		completeCorrectionGroupPair(t, f, a, b)
		requireCorrectionGroup(t, f, a, b.group)
		requireCorrectionGroup(t, f, b, b.group)
	})

	t.Run("different_external_groups", func(t *testing.T) {
		f := newConfiguredCorrectionGroupFixture(t)
		a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
		programBatch := f.batch(t, "program")
		matchCorrectionGroupMusicBrainz(t, f, programBatch, a, uuid.New())
		matchCorrectionGroupMusicBrainz(t, f, programBatch, b, uuid.New())
		completeCorrectionGroupPair(t, f, a, b)
		requireCorrectionGroup(t, f, a, a.group)
		requireCorrectionGroup(t, f, b, b.group)
	})

	t.Run("preserve_existing_external_join", func(t *testing.T) {
		f := newConfiguredCorrectionGroupFixture(t)
		a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
		programBatch := f.batch(t, "program")
		external := uuid.New()
		release := curationCLink("release", b.id, uuid.New())
		release.ExternalGroupID = external
		req := curationCLinkRequest(b.id, programBatch, release)
		curationCApplyLinks(t, f, req)
		curationCApplyLinks(t, f, curationCLinkRequest(f.b, programBatch, curationCLink("release_group", f.groupB, external)))
		joined, err := f.writer.JoinGroup(t.Context(), curation.JoinRequest{
			ReleaseID: b.id, GroupID: f.groupB, Source: req.Source, BatchID: programBatch, Key: uuid.New(),
		})
		requireCurationOK(t, err)
		if joined.PreviousGroupID != b.group {
			t.Fatalf("MusicBrainz 归组的原入口为 %s，期望 %s", joined.PreviousGroupID, b.group)
		}
		completeCorrectionGroupPair(t, f, a, b)
		requireCorrectionGroup(t, f, a, f.groupB)
		if revision := requireCorrectionGroup(t, f, b, f.groupB); int64(revision) != joined.Revision {
			t.Fatalf("已由 MusicBrainz 归组的发行版本号为 %d，期望 %d", revision, joined.Revision)
		}
	})
}

func TestPostgreSQLCorrectionGroupsIdentityBoundaries(t *testing.T) {
	for _, tc := range []struct{ name, key, artist string }{
		{"different_album_artist", correctionGroupKey, "另一位合成专辑艺人"},
		{"different_key", "潮汐来信", correctionGroupArtist},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newConfiguredCorrectionGroupFixture(t)
			a, b := seedCorrectionGroupPair(t, f, tc.key, tc.artist)
			completeCorrectionGroupPair(t, f, a, b)
			requireCorrectionGroup(t, f, a, a.group)
			requireCorrectionGroup(t, f, b, b.group)
		})
	}

	t.Run("conflicting_active_keys", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
		c := seedCorrectionGroupRelease(t, f, "潮汐来信", correctionGroupArtist, "Studio Edition")
		batch := f.batch(t, "model")
		for _, release := range []correctionGroupRelease{a, b, c} {
			completeCorrectionGroup(t, f, batch, release)
		}
		// 夹具模拟盘点前已有的持久化数据，乙同时是两个有效修正范围的成员。
		mustExec(t, f.application, `UPDATE curation_correction_scopes SET release_ids=array_append(release_ids,$1::uuid) WHERE release_ids=ARRAY[$2::uuid]`, b.id, c.id)
		mustExec(t, f.application, `INSERT INTO curation_correction_values(directory_key,source_digest,release_id,field,before_value,value,sources,operation_id)
	SELECT directory_key,source_digest,$1,field,before_value,value,sources,operation_id
	FROM curation_correction_values WHERE release_id=$2 AND field='group'`, b.id, c.id)
		b3RequireCount(t, f.application, 2, `SELECT count(DISTINCT value) FROM curation_correction_values WHERE release_id=$1 AND field='group'`, b.id)
		configureCorrectionGroupModel(t, f)
		requireCurationOK(t, f.writer.ReconcileCorrectionGroups(t.Context()))
		for _, release := range []correctionGroupRelease{a, b, c} {
			requireCorrectionGroup(t, f, release, release.group)
		}
	})
}

func TestPostgreSQLCorrectionGroupsManualControl(t *testing.T) {
	t.Run("preserve_manual_join", func(t *testing.T) {
		f := newConfiguredCorrectionGroupFixture(t)
		a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
		_, manualRevision := f.join(t, b.id, 1, f.groupB)
		completeCorrectionGroupPair(t, f, a, b)
		requireCorrectionGroup(t, f, a, a.group)
		if revision := requireCorrectionGroup(t, f, b, f.groupB); revision != manualRevision {
			t.Fatalf("人工归组后的版本号为 %d，期望 %d", revision, manualRevision)
		}
	})

	t.Run("suppress_after_manual_revert", func(t *testing.T) {
		f := newConfiguredCorrectionGroupFixture(t)
		a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
		completeCorrectionGroupPair(t, f, a, b)
		requireCorrectionGroup(t, f, b, a.group)
		revert := f.undo(t, correctionGroupMoveID(t, f, b))["operation_id"].(string)
		curationCRequireMarker(t, f, "release", b.id, "group_join", a.group, revert, map[string]string{"group_id": a.group})
		requireCurationOK(t, f.writer.ReconcileCorrectionGroups(t.Context()))
		requireCorrectionGroup(t, f, a, a.group)
		requireCorrectionGroup(t, f, b, b.group)
	})
}

func TestPostgreSQLCorrectionGroupsWithdrawal(t *testing.T) {
	for _, tc := range []struct {
		name        string
		manual      bool
		localChange bool
	}{
		{name: "withdraw_all_corrections"},
		{name: "local_text_invalidates_anchor", localChange: true},
		{name: "preserve_later_manual_join", manual: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newConfiguredCorrectionGroupFixture(t)
			a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
			completeCorrectionGroupPair(t, f, a, b)
			revision := requireCorrectionGroup(t, f, b, a.group)
			opID := correctionGroupMoveID(t, f, b)
			wantGroup := b.group
			if tc.manual {
				wantGroup = f.groupB
				_, revision = f.join(t, b.id, revision, wantGroup)
			}
			if tc.localChange {
				mustExec(t, f.application, `UPDATE tracks SET relative_path='Deluxe Edition/潮汐信箱/新文件名.flac' WHERE id=$1`, a.track)
				projectCorrections(t, f.application, a.id)
				b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_scopes WHERE release_ids=ARRAY[$1::uuid] AND status='waiting' AND operation_id IS NULL`, a.id)
			} else {
				resp := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "all"}))
				if resp["reverted"] != float64(2) || len(resp["skipped"].([]any)) != 0 {
					t.Fatalf("整批撤销两张发行的修正：%v", resp)
				}
			}
			requireCorrectionGroup(t, f, a, a.group)
			gotRevision := requireCorrectionGroup(t, f, b, wantGroup)
			record, err := operations.Load(t.Context(), f.application.database, opID)
			requireCurationOK(t, err)
			if tc.manual {
				if gotRevision != revision || record.RevertedByID != "" {
					t.Errorf("人工归组后版本号为 %d，期望 %d，模型归组撤销编号为 %q", gotRevision, revision, record.RevertedByID)
				}
			} else if record.RevertedByID == "" {
				t.Errorf("模型归组 %s 缺少撤销记录", opID)
			}
			b3RequireCount(t, f.application, 0, `SELECT count(*) FROM curation_suppressions WHERE subject='group_join'`)
			for _, r := range []correctionGroupRelease{a, b} {
				var detail correctionGroupReleaseJSON
				getJSON(t, f.application, &f.ordinary, "/api/v1/releases/"+r.id, &detail)
				if string(detail.GroupTitle) != "null" {
					t.Errorf("撤回后 %q 的 group_title 为 %s，期望 null", r.title, detail.GroupTitle)
				}
			}
		})
	}
}

func TestPostgreSQLCorrectionGroupsPatrolRequiresModel(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	a, b := seedCorrectionGroupPair(t, f, correctionGroupKey, correctionGroupArtist)
	completeCorrectionGroupPair(t, f, a, b)
	requireCurationOK(t, f.writer.ReconcileCorrectionGroups(t.Context()))
	requireCorrectionGroup(t, f, a, a.group)
	requireCorrectionGroup(t, f, b, b.group)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations WHERE operation_type='release_group_change'`)

	configureCorrectionGroupModel(t, f)
	requireCurationOK(t, f.writer.ReconcileCorrectionGroups(t.Context()))
	requireCorrectionGroup(t, f, a, a.group)
	requireCorrectionGroup(t, f, b, a.group)
}
