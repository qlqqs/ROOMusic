package program

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestPostgreSQLProgramRule113MediaFamilyUpgrade(t *testing.T) {
	const oldVersion, newVersion, generation = 112, MatchRuleVersion, 7
	const groupTitle, exactTitle, artist = "合成组级专辑", "合成确切专辑", "合成乐队"
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	f := newPendingRefreshFixture(t)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	now := time.Date(2026, 1, 4, 13, 0, 0, 0, time.UTC)
	oldChecked := now.Add(-time.Hour)
	groupID, exactGroupID, exactExternalID := uuid.New(), uuid.New(), uuid.New()

	seedMatch := func(title, level string, link curation.LinkIntent) string {
		t.Helper()
		id, _ := f.release(t, title, artist)
		f.exec(t, `UPDATE releases SET curation_confirmed=true,media_type='web' WHERE id=$1`, id)
		f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, id)
		f.refreshLayers(t, id)
		link.ObjectID = id
		_, err := f.writer.ApplyLinks(ctx, curation.LinkRequest{
			ReleaseID: id, ExternalSource: "musicbrainz", Method: "search", Confidence: "certain", Key: uuid.New(),
			Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成规则 112 对应"},
			Links:  []curation.LinkIntent{link}, CheckEvidence: func(context.Context, *sql.Tx) error { return nil },
		})
		requirePendingRefreshOK(t, err)
		result := curation.ReleaseMatchResult{Source: "musicbrainz", Status: "matched", CheckedAt: &oldChecked}
		state := curation.WorkState{
			Subject: "release", TargetID: id, Status: "matched", RuleVersion: oldVersion, MatchRuleVersion: oldVersion,
			Generation: generation, Result: jsonValue(map[string]string{
				"method": "search", "level": level, "track_fields": "done", "artist_links": "done", "release_merge": "done",
			}),
		}
		if level == "release_group" {
			result.MultipleEditions = true
			next := oldChecked.Add(editionReviewInterval)
			state.NextAttemptAt = &next
		}
		requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, id, result))
		rows, err := f.writer.LoadCurationEvidence(ctx, []string{id})
		requirePendingRefreshOK(t, err)
		e := rows[id]
		if e.MediaType != "web" || len(e.Barcodes) != 0 || e.CatalogNumber != "" {
			t.Fatalf("合成样本应只有 web 介质线索，实际为 %q，条码 %v，目录号 %q", e.MediaType, e.Barcodes, e.CatalogNumber)
		}
		releaseInputs(e).record(&state)
		requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))
		return id
	}
	groupRelease := seedMatch(groupTitle, "release_group", curation.LinkIntent{ObjectType: "release_group_match", ExternalID: groupID})
	exactRelease := seedMatch(exactTitle, "release", curation.LinkIntent{ObjectType: "release", ExternalID: exactExternalID, ExternalGroupID: exactGroupID})

	_, cd := b3Album(2)
	cd.ID, cd.Title, cd.Complete, cd.Barcode, cd.Labels = uuid.New(), groupTitle, true, "", nil
	cd.Group = sources.Group{ID: groupID, Title: groupTitle, PrimaryType: "Album"}
	cd.Artists = []sources.Credit{{Name: artist, ArtistID: uuid.New()}}
	cd.Media[0].TrackCount = len(cd.Media[0].Tracks)
	for i := range cd.Media[0].Tracks {
		cd.Media[0].Tracks[i].ID, cd.Media[0].Tracks[i].RecordingID = uuid.New(), uuid.New()
		cd.Media[0].Tracks[i].Title = fmt.Sprintf("曲%d", i+1)
	}
	digital := cd
	digital.ID = uuid.New()
	digital.Media = slices.Clone(cd.Media)
	digital.Media[0].Format = "Digital Media"
	finder := &editionQueryFixture{byName: func(q curation.ReleaseSearch) curation.ReleasePage {
		if q.Title == groupTitle {
			return editionPage(cd, digital)
		}
		return editionPage()
	}}
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder,
	})
	w := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil,
		Options{Now: func() time.Time { return now }})
	ids := []string{groupRelease, exactRelease}
	before, err := f.writer.LoadCurationEvidence(ctx, ids)
	requirePendingRefreshOK(t, err)
	if before[groupRelease].ReleaseGroupMatchID != groupID || before[groupRelease].ExternalID != "" || before[exactRelease].ExternalID != exactExternalID {
		t.Fatalf("规则 112 初始对应不符，组级编号 %q、组级发行编号 %q、确切发行编号 %q",
			before[groupRelease].ReleaseGroupMatchID, before[groupRelease].ExternalID, before[exactRelease].ExternalID)
	}

	requirePendingRefreshOK(t, w.refreshQueueProjection(ctx))
	groupState := testQueueWorkState(t, w, "release", groupRelease)
	exactState := testQueueWorkState(t, w, "release", exactRelease)
	if groupState.MatchRuleVersion != oldVersion || groupState.RequeryMatchVersion != newVersion || exactState.RequeryMatchVersion != 0 {
		t.Fatalf("规则 %d 应登记组级重查，组级版本 %d、待重查版本 %d、确切版待重查版本 %d",
			newVersion, groupState.MatchRuleVersion, groupState.RequeryMatchVersion, exactState.RequeryMatchVersion)
	}
	requirePendingRefreshOK(t, w.drainQueues(ctx, []string{"release"}))
	if !slices.Contains(finder.lookups, "name:"+groupTitle) || slices.Contains(finder.lookups, "name:"+exactTitle) || slices.Contains(finder.releaseReads, exactExternalID) {
		t.Fatalf("应重查组级对应，实际查询 %v、详情 %v", finder.lookups, finder.releaseReads)
	}

	after, err := f.writer.LoadCurationEvidence(ctx, ids)
	requirePendingRefreshOK(t, err)
	group, exact := after[groupRelease], after[exactRelease]
	if group.ExternalID != digital.ID || group.ExternalGroupID != groupID || group.ReleaseGroupMatchID != "" {
		t.Fatalf("组级对应应换成同组数字发行 %s，实际发行 %s、组 %s、组级对应 %q",
			digital.ID, group.ExternalID, group.ExternalGroupID, group.ReleaseGroupMatchID)
	}
	if exact.ExternalID != exactExternalID || exact.ExternalGroupID != exactGroupID || exact.ReleaseGroupMatchID != "" {
		t.Fatalf("确切发行应保留编号 %s 和组 %s，实际发行 %s、组 %s、组级对应 %q",
			exactExternalID, exactGroupID, exact.ExternalID, exact.ExternalGroupID, exact.ReleaseGroupMatchID)
	}
	for _, tc := range []struct {
		id, externalID string
		checkedAt      time.Time
		wantGeneration int
	}{
		{groupRelease, digital.ID, now, generation + 1},
		{exactRelease, exactExternalID, oldChecked, generation},
	} {
		state := testQueueWorkState(t, w, "release", tc.id)
		if state.Status != "matched" || state.MatchRuleVersion != newVersion || state.RequeryMatchVersion != 0 || state.Generation != tc.wantGeneration {
			t.Fatalf("发行 %s 的升级状态不符：%+v", tc.id, state)
		}
		var persisted bool
		requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_edition_matches
			WHERE release_id=$1 AND external_id=$2 AND checked_at=$3 AND level='release' AND NOT version_uncertain)`,
			tc.id, tc.externalID, tc.checkedAt).Scan(&persisted))
		if !persisted {
			t.Errorf("发行 %s 未保存确切匹配 %s，核对时间应为 %s", tc.id, tc.externalID, tc.checkedAt)
		}
	}
}
