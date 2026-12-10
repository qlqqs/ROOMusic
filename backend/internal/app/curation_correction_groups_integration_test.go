package app

import (
	"encoding/json"
	"net/http"
	"path"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

const localAlbumName = "Harbor Notes"
const localAlbumArtist = "合成专辑艺人"

type localAlbumVersion struct {
	id, group, album, title, edition string
	tracks                           []string
}

func newConfiguredCorrectionGroupFixture(t *testing.T) *curationFixture {
	t.Helper()
	f := newCurationFixture(t)
	f.enable(t)
	model := "mock-model"
	_, err := f.writer.UpdateModelSettings(t.Context(), f.admin.id, nil, nil, curation.ModelSettingsPatch{Model: &model})
	requireCurationOK(t, err)
	return f
}

func seedLocalAlbumVersion(t *testing.T, f *curationFixture, album, artist, edition string, count int) localAlbumVersion {
	t.Helper()
	app := f.application
	title := album + " (" + edition + ")"
	id, tracks := b3ReleaseTracks(t, app, f.rootID, title, artist, count)
	directory := edition + "/" + album
	mustExec(t, app, `UPDATE releases SET album_artist=$2,relative_directory=$3 WHERE id=$1`, id, artist, directory)
	mustExec(t, app, `UPDATE tracks SET title='灯塔来信 '||position,artist='合成演奏者',duration_seconds=170.25+position*7,
 relative_path=$2||'/'||position||'.flac' WHERE id=ANY($1::uuid[])`, tracks, directory)
	mustExec(t, app, `INSERT INTO track_identifiers(track_id,kind,value,ordinal)
 SELECT id,'isrc','QMZ9X24'||lpad(position::text,5,'0'),1 FROM tracks WHERE id=ANY($1::uuid[])`, tracks)
	refreshFixtureLayers(t, app, id)
	group, _, _ := f.state(t, id)
	return localAlbumVersion{id: id, group: group, album: album, title: title, edition: edition, tracks: tracks}
}

func seedLocalAlbumPair(t *testing.T, f *curationFixture) (localAlbumVersion, localAlbumVersion) {
	t.Helper()
	a := seedLocalAlbumVersion(t, f, localAlbumName, localAlbumArtist, "Anniversary Edition", 3)
	b := seedLocalAlbumVersion(t, f, localAlbumName, localAlbumArtist, "Deluxe Edition", 3)
	mustExec(t, f.application, `UPDATE releases SET created_at='2025-01-01' WHERE id=$1`, a.id)
	return a, b
}

func requireLocalAlbumGroup(t *testing.T, f *curationFixture, version localAlbumVersion, want string) int {
	t.Helper()
	group, revision, _ := f.state(t, version.id)
	if group != want {
		t.Fatalf("%q 所属入口为 %s，期望 %s", version.title, group, want)
	}
	return int(revision)
}

func localAlbumJoinID(t *testing.T, f *curationFixture, version localAlbumVersion) string {
	t.Helper()
	return programString(t, f.application, `SELECT id FROM operations WHERE operation_type='release_group_change'
 AND target_id=$1 AND origin->>'source'='curation' AND origin->>'mode'='program' AND origin->>'provider'='local_tracks'`, version.id)
}

func matchLocalAlbumVersion(t *testing.T, f *curationFixture, batch string, v localAlbumVersion, remoteGroup string) {
	t.Helper()
	release := curationCLink("release", v.id, uuid.New())
	release.ExternalGroupID = remoteGroup
	curationCApplyLinks(t, f, curationCLinkRequest(v.id, batch, release, curationCLink("release_group", v.group, remoteGroup)))
}

func TestPostgreSQLLocalAlbumGroupsExistingLibrary(t *testing.T) {
	f := newProgramFixture(t)
	f.enable(t)
	f.sourceEnabled(t, "musicbrainz", false)
	app := f.application
	short := seedLocalAlbumVersion(t, f.curationFixture, "Harbor Notes", localAlbumArtist, "Anniversary Edition", 5)
	long := seedLocalAlbumVersion(t, f.curationFixture, "HARBOR NOTES", localAlbumArtist, "Deluxe Edition", 17)
	mustExec(t, app, `UPDATE releases SET created_at='2025-01-01',barcode='0012345678905' WHERE id=$1`, short.id)
	mustExec(t, app, `UPDATE releases SET barcode='0012345678912' WHERE id=$1`, long.id)
	secondDisc := uuid.New()
	mustExec(t, app, `INSERT INTO media(id,release_id,position) VALUES($1,$2,2)`, secondDisc, long.id)
	mustExec(t, app, `UPDATE tracks SET medium_id=$2,disc_number=2,position=position-12 WHERE id=ANY($1::uuid[])`, long.tracks[12:], secondDisc)
	refreshFixtureLayers(t, app, short.id, long.id)

	f.run(t)
	requireLocalAlbumGroup(t, f.curationFixture, short, short.group)
	revision := requireLocalAlbumGroup(t, f.curationFixture, long, short.group)
	entry := albumTitleRepresentative(t, f.curationFixture, short.group)
	if entry.ReleaseCount != 2 {
		t.Fatalf("专辑列表入口应有两个版本，实际 %d", entry.ReleaseCount)
	}
	var group catalog.ReleaseGroupDetail
	getJSON(t, app, &f.ordinary, "/api/v1/release-groups/"+short.group, &group)
	if len(group.Releases) != 2 || group.Releases[0].ID != short.id || group.Releases[1].ID != long.id {
		t.Fatalf("入口应展示两个独立版本，实际 %+v", group.Releases)
	}
	oldEntry := app.request(t, http.MethodGet, "/api/v1/release-groups/"+long.group, nil, &f.ordinary, nil)
	requireAPIError(t, oldEntry, http.StatusNotFound, "not_found")

	for _, tc := range []struct {
		version localAlbumVersion
		barcode string
		discs   []int
	}{{short, "0012345678905", []int{5}}, {long, "0012345678912", []int{12, 5}}} {
		var detail struct {
			catalog.ReleaseDetail
			LegacyGroupTitle json.RawMessage `json:"group_title"`
		}
		getJSON(t, app, &f.ordinary, "/api/v1/releases/"+tc.version.id, &detail)
		requireAlbumTitleFields(t, "发行详情", tc.version.id, detail.ReleaseSummary,
			albumTitleFields{tc.version.title, tc.version.album, tc.version.edition, nil})
		if string(detail.LegacyGroupTitle) != "null" || detail.Barcode == nil || *detail.Barcode != tc.barcode || len(detail.Media) != len(tc.discs) {
			t.Fatalf("发行 %q 的条码、碟片或兼容字段有误：%+v", tc.version.title, detail)
		}
		var offset int
		for i, n := range tc.discs {
			disc := detail.Media[i]
			if disc.Position != i+1 || len(disc.Tracks) != n {
				t.Fatalf("%q 第 %d 碟应有 %d 首，实际 %+v", tc.version.title, i+1, n, disc)
			}
			for j, track := range disc.Tracks {
				if track.ID != tc.version.tracks[offset+j] || track.Position != j+1 {
					t.Fatalf("%q 第 %d 碟第 %d 首身份或顺序变动：%+v", tc.version.title, i+1, j+1, track)
				}
			}
			offset += n
		}
	}
	b3RequireCount(t, app, 0, `SELECT count(*) FROM external_links WHERE source='musicbrainz'`)
	join := localAlbumJoinID(t, f.curationFixture, long)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM operations WHERE id=$1 AND after_state->'local_album_evidence'->>'anchor_release_id'=$2
 AND after_state->'local_album_evidence' @> '{"matched_tracks":5,"identified_tracks":5}'`, join, short.id)
	f.clock.advance(t, 7*time.Hour)
	if got := requireLocalAlbumGroup(t, f.curationFixture, long, short.group); got != revision {
		t.Fatalf("重复盘点后版本号从 %d 变成 %d", revision, got)
	}
	b3RequireCount(t, app, 1, `SELECT count(*) FROM operations WHERE operation_type='release_group_change'`)
}

func TestPostgreSQLLocalAlbumGroupsBoundaries(t *testing.T) {
	for _, change := range []string{"album_name", "album_artist", "recording_conflict", "same_title_different_tracks", "track_positions", "one_track_in_common"} {
		t.Run(change, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			a, b := seedLocalAlbumPair(t, f)
			switch change {
			case "album_name":
				mustExec(t, f.application, `UPDATE releases SET title='另一张合成专辑 (Deluxe Edition)' WHERE id=$1`, b.id)
			case "album_artist":
				mustExec(t, f.application, `UPDATE releases SET album_artist='另一组艺人' WHERE id=$1`, b.id)
			case "recording_conflict":
				mustExec(t, f.application, `UPDATE track_identifiers SET value='QMZ9X2400900' WHERE track_id=$1 AND kind='isrc'`, b.tracks[2])
			case "same_title_different_tracks":
				mustExec(t, f.application, `DELETE FROM track_identifiers WHERE track_id=ANY($1::uuid[]) AND kind='isrc'`, b.tracks)
				mustExec(t, f.application, `UPDATE tracks SET title='重录版本 '||position,duration_seconds=duration_seconds+15 WHERE id=ANY($1::uuid[])`, b.tracks)
			case "track_positions":
				mustExec(t, f.application, `UPDATE tracks SET position=position+3 WHERE id=ANY($1::uuid[])`, b.tracks)
			case "one_track_in_common":
				mustExec(t, f.application, `UPDATE tracks SET source_status='missing' WHERE id=ANY($1::uuid[])`, b.tracks[1:])
			}
			refreshFixtureLayers(t, f.application, b.id)
			requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), b.id))
			requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
			requireLocalAlbumGroup(t, f, a, a.group)
			requireLocalAlbumGroup(t, f, b, b.group)
		})
	}

	t.Run("single_and_album", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		a, b := seedLocalAlbumPair(t, f)
		mustExec(t, f.application, `UPDATE releases SET title=$2,album_types=ARRAY['Single'] WHERE id=$1`, a.id, localAlbumName+" - Single")
		mustExec(t, f.application, `UPDATE releases SET album_types=ARRAY['Album'] WHERE id=$1`, b.id)
		refreshFixtureLayers(t, f.application, a.id, b.id)
		for _, v := range []localAlbumVersion{a, b} {
			var detail catalog.ReleaseDetail
			getJSON(t, f.application, &f.ordinary, "/api/v1/releases/"+v.id, &detail)
			if detail.AlbumTitle != localAlbumName {
				t.Fatalf("明确类型冲突用例的显示名为 %q，期望 %q", detail.AlbumTitle, localAlbumName)
			}
		}
		requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
		requireLocalAlbumGroup(t, f, a, a.group)
		requireLocalAlbumGroup(t, f, b, b.group)
	})

	t.Run("three_tracks_without_isrc", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		a, b := seedLocalAlbumPair(t, f)
		mustExec(t, f.application, `DELETE FROM track_identifiers WHERE kind='isrc'`)
		refreshFixtureLayers(t, f.application, a.id, b.id)
		requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), b.id))
		requireLocalAlbumGroup(t, f, b, a.group)
	})
}

func TestPostgreSQLLocalAlbumGroupsExternalIdentity(t *testing.T) {
	t.Run("matched_anchor_and_ignored_edition", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		a, b := seedLocalAlbumPair(t, f)
		matchLocalAlbumVersion(t, f, f.batch(t, "program"), b, uuid.New())
		digest := seedUnmatchedResult(t, f.application, a.id, nil)
		_, err := f.writer.DismissMatchConflict(t.Context(), a.id, f.admin.id, uuid.New(), curation.MatchDismissal{
			Source: "musicbrainz", FileDigest: digest, Reason: "没有相同条码的数字版",
		}, "")
		requireCurationOK(t, err)
		requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), a.id))
		requireLocalAlbumGroup(t, f, a, b.group)
		requireLocalAlbumGroup(t, f, b, b.group)
		b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_match_dismissals WHERE release_id=$1 AND file_digest=curation_release_file_digest($1)`, a.id)
		b3RequireCount(t, f.application, 0, `SELECT count(*) FROM external_links WHERE object_id=$1`, a.id)
	})

	t.Run("different_external_groups", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		a, b := seedLocalAlbumPair(t, f)
		batch := f.batch(t, "program")
		matchLocalAlbumVersion(t, f, batch, a, uuid.New())
		matchLocalAlbumVersion(t, f, batch, b, uuid.New())
		c := seedLocalAlbumVersion(t, f, localAlbumName, localAlbumArtist, "Expanded Edition", 3)
		requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
		for _, version := range []localAlbumVersion{a, b, c} {
			requireLocalAlbumGroup(t, f, version, version.group)
		}
	})
}

func TestPostgreSQLLocalAlbumGroupsManualControl(t *testing.T) {
	t.Run("manual_join", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		a, b := seedLocalAlbumPair(t, f)
		_, revision := f.join(t, b.id, 1, f.groupB)
		requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
		requireLocalAlbumGroup(t, f, a, a.group)
		if got := requireLocalAlbumGroup(t, f, b, f.groupB); got != revision {
			t.Fatalf("人工归组后的版本号变为 %d，期望 %d", got, revision)
		}
	})

	for _, action := range []string{"undo", "detach_anchor"} {
		t.Run(action, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			a, b := seedLocalAlbumPair(t, f)
			requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
			requireLocalAlbumGroup(t, f, b, a.group)
			wantA, wantB := a.group, b.group
			if action == "undo" {
				f.undo(t, localAlbumJoinID(t, f, b))
			} else {
				_, rev, _ := f.state(t, a.id)
				resp := f.post(t, &f.admin, a.id, uuid.New(), detachBody(int(rev)))
				if resp.Code != http.StatusOK {
					t.Fatal(resp.Code, resp.Body.String())
				}
				wantA = decodeJSONMap(t, resp)["group_id"].(string)
				wantB = a.group
			}
			// 颠倒新旧顺序，让另一个入口成为首选，验证人工决定同样约束反向归组。
			mustExec(t, f.application, `UPDATE releases SET created_at='2024-01-01' WHERE id=$1`, b.id)
			requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), a.id))
			requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
			requireLocalAlbumGroup(t, f, a, wantA)
			requireLocalAlbumGroup(t, f, b, wantB)
		})
	}
}

func TestPostgreSQLLocalAlbumGroupsSurviveCorrectionRedo(t *testing.T) {
	f := newConfiguredCorrectionGroupFixture(t)
	a := seedLocalAlbumVersion(t, f, localAlbumName, localAlbumArtist, "海岸来信", 3)
	b := seedLocalAlbumVersion(t, f, localAlbumName, localAlbumArtist, "灯塔来信", 3)
	mustExec(t, f.application, `UPDATE releases SET created_at='2025-01-01' WHERE id=$1`, a.id)
	requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
	requireLocalAlbumGroup(t, f, b, b.group)

	batch := f.batch(t, "model")
	for _, v := range []localAlbumVersion{a, b} {
		projectCorrections(t, f.application, v.id)
		run, item := claimCorrection(t, f.writer)
		dir := path.Dir(item.Releases[0].Files[0].Path)
		segment := 0
		completeCorrection(t, f, run, batch, item, curation.FillField{Target: v.id, Field: "edition", Value: v.edition,
			Source: curation.FillCitation{Directory: dir, Segment: &segment, Quote: v.edition}})
	}
	requireLocalAlbumGroup(t, f, b, a.group)
	join := localAlbumJoinID(t, f, b)
	mustExec(t, f.application, `UPDATE tracks SET relative_path=$2 WHERE id=$1`, a.tracks[0], a.edition+"/"+a.album+"/新路径.flac")
	projectCorrections(t, f.application, a.id)
	requireCurationOK(t, f.writer.ReverifyCorrections(t.Context()))
	run, item := claimCorrection(t, f.writer)
	completeCorrection(t, f, run, batch, item)
	resp := correctionOK(t, correctionPost(t, f, correctionAPI+"/revert", uuid.New(), map[string]string{"scope": "all"}))
	if resp["reverted"].(float64) < 1 {
		t.Fatalf("应撤回仍有效的版本说明：%v", resp)
	}
	requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
	requireLocalAlbumGroup(t, f, a, a.group)
	requireLocalAlbumGroup(t, f, b, a.group)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, join)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM operations WHERE operation_type='release_group_change'`)
}

func TestPostgreSQLLocalAlbumGroupsManualDisplayName(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	a, b := seedLocalAlbumPair(t, f)
	_, revision := f.correct(t, b.id, 1, map[string]any{"album_title": setChange("另一张合成专辑")})
	requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), b.id))
	requireLocalAlbumGroup(t, f, b, b.group)

	_, revision = f.correct(t, b.id, revision, map[string]any{"album_title": nullChange})
	projectedField{b.id, "", "album_title"}.requireLayer(t, f.application, expectedFieldLayer{"manual", "", true, true})
	requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), b.id))
	requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
	requireLocalAlbumGroup(t, f, a, a.group)
	requireLocalAlbumGroup(t, f, b, b.group)

	f.correct(t, b.id, revision, map[string]any{"album_title": clearChange})
	requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), b.id))
	requireLocalAlbumGroup(t, f, b, a.group)
}

func TestPostgreSQLLocalAlbumGroupsProtectedEntries(t *testing.T) {
	for _, kind := range []string{"favorite", "rating", "default_version", "both_favorites"} {
		t.Run(kind, func(t *testing.T) {
			f := newCurationFixture(t)
			f.enable(t)
			a, b := seedLocalAlbumPair(t, f)
			app := f.application
			personal := personalFixture{t: t, app: app, user: f.ordinary}
			switch kind {
			case "favorite", "both_favorites":
				personalOK(t, personal.call(http.MethodPut, favoritesURL+"/albums/"+b.group, nil), http.StatusOK)
				if kind == "both_favorites" {
					personal.user = f.admin
					personalOK(t, personal.call(http.MethodPut, favoritesURL+"/albums/"+a.group, nil), http.StatusOK)
				}
			case "rating":
				requireRatingHTTP(t, personal.call(http.MethodPut, ratingsURL+"/albums/"+b.group, map[string]int{"rating": 4}), http.StatusOK)
			case "default_version":
				resp := app.request(t, http.MethodPost, defaultPath(b.group), defaultBody(1, b.id), &f.admin, idempotencyHeader(uuid.New()))
				requireProjectionResponse(t, resp.Code, resp.Body.String())
			}

			requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
			requireLocalAlbumGroup(t, f, b, b.group)
			if kind == "both_favorites" {
				requireLocalAlbumGroup(t, f, a, a.group)
				b3RequireCount(t, app, 2, `SELECT count(*) FROM favorite_albums WHERE (user_id=$1 AND group_id=$2) OR (user_id=$3 AND group_id=$4)`,
					f.ordinary.id, b.group, f.admin.id, a.group)
				return
			}
			requireLocalAlbumGroup(t, f, a, b.group)
			switch kind {
			case "favorite":
				b3RequireCount(t, app, 1, `SELECT count(*) FROM favorite_albums WHERE user_id=$1 AND group_id=$2`, f.ordinary.id, b.group)
			case "rating":
				b3RequireCount(t, app, 1, `SELECT count(*) FROM rating_albums WHERE user_id=$1 AND group_id=$2 AND rating=4`, f.ordinary.id, b.group)
			case "default_version":
				var detail catalog.ReleaseGroupDetail
				getJSON(t, app, &f.ordinary, "/api/v1/release-groups/"+b.group, &detail)
				if detail.DefaultReleaseID == nil || *detail.DefaultReleaseID != b.id || detail.Representative.ID != b.id {
					t.Fatalf("归组后的默认版和代表版应沿用 %s，实际 %+v", b.id, detail)
				}
			}
		})
	}
}

func TestPostgreSQLLocalAlbumGroupsWaitForStableScan(t *testing.T) {
	t.Run("partial_album", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		a, b := seedLocalAlbumPair(t, f)
		mustExec(t, f.application, `UPDATE tracks SET source_status='missing' WHERE id=$1`, a.tracks[2])
		refreshFixtureLayers(t, f.application, a.id)
		for _, confirmed := range []bool{false, true} {
			mustExec(t, f.application, `UPDATE releases SET curation_confirmed=$2,curation_changed_at=now() WHERE id=$1`, a.id, confirmed)
			requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), b.id))
			requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
			requireLocalAlbumGroup(t, f, a, a.group)
			requireLocalAlbumGroup(t, f, b, b.group)
		}
		mustExec(t, f.application, `UPDATE releases SET curation_changed_at=now()-interval '61 seconds' WHERE id=$1`, a.id)
		scan := uuid.New()
		mustExec(t, f.application, `INSERT INTO scan_runs(id,status,started_at) VALUES($1,'running',now())`, scan)
		requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), b.id))
		requireLocalAlbumGroup(t, f, b, b.group)
		mustExec(t, f.application, `UPDATE scan_runs SET status='succeeded',finished_at=now() WHERE id=$1`, scan)
		requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
		requireLocalAlbumGroup(t, f, a, a.group)
		requireLocalAlbumGroup(t, f, b, a.group)
	})
	t.Run("unfinished_third_candidate", func(t *testing.T) {
		f := newCurationFixture(t)
		f.enable(t)
		short, long := seedLocalAlbumPair(t, f)
		other := seedLocalAlbumVersion(t, f, localAlbumName, localAlbumArtist, "Expanded Edition", 3)
		app := f.application
		mustExec(t, app, `UPDATE tracks SET source_status='missing' WHERE id=ANY($1::uuid[])`, []string{short.tracks[2], other.tracks[2]})
		mustExec(t, app, `UPDATE releases SET curation_confirmed=false,curation_changed_at=now() WHERE id=$1`, other.id)
		mustExec(t, app, `UPDATE track_identifiers SET value='QMZ9X2400400' WHERE track_id=$1 AND kind='isrc'`, other.tracks[2])
		refreshFixtureLayers(t, app, short.id, other.id)
		checkSeparate := func() {
			t.Helper()
			requireCurationOK(t, f.writer.RefreshReleaseLocalAlbumGroups(t.Context(), short.id))
			requireCurationOK(t, f.writer.ReconcileLocalAlbumGroups(t.Context()))
			for _, v := range []localAlbumVersion{short, long, other} {
				requireLocalAlbumGroup(t, f, v, v.group)
			}
		}
		checkSeparate()
		// 第三首扫描完成后，短版与两个长版都相符，但两张长版自己的录音有冲突。
		mustExec(t, app, `UPDATE tracks SET source_status='present' WHERE id=$1`, other.tracks[2])
		mustExec(t, app, `UPDATE releases SET curation_confirmed=true,curation_changed_at=now()-interval '61 seconds' WHERE id=$1`, other.id)
		refreshFixtureLayers(t, app, other.id)
		checkSeparate()
	})
}
