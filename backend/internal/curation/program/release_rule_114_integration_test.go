package program

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestPostgreSQLProgramRule114BarcodeUpgrade(t *testing.T) {
	const oldVersion, newVersion, generation = 113, MatchRuleVersion, 7
	const title, artist = "合成条码专辑", "合成乐队"
	const localBarcode, remoteBarcode = "00123456789012", "123456789012"
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	f := newPendingRefreshFixture(t)
	requirePendingRefreshOK(t, testsupport.SetArtistProjectionVersionCurrent(ctx, f.db))
	_, err := f.writer.SetSettings(ctx, f.adminID, true)
	requirePendingRefreshOK(t, err)
	releaseID, _ := f.release(t, title, artist)
	f.exec(t, `UPDATE releases SET curation_confirmed=true,media_type='web',barcode=$2 WHERE id=$1`, releaseID, localBarcode)
	f.exec(t, `UPDATE tracks SET duration_seconds=100 WHERE medium_id IN (SELECT id FROM media WHERE release_id=$1)`, releaseID)
	f.refreshLayers(t, releaseID)

	now := time.Date(2026, 1, 4, 13, 0, 0, 0, time.UTC)
	oldChecked := now.Add(-time.Hour)
	_, digital := b3Album(2)
	digital.ID, digital.Title, digital.Complete, digital.Barcode, digital.Labels = uuid.New(), title, true, remoteBarcode, nil
	digital.Group = sources.Group{ID: uuid.New(), Title: title, PrimaryType: "Album"}
	digital.Artists = []sources.Credit{{Name: artist, ArtistID: uuid.New()}}
	digital.Media[0].Format, digital.Media[0].TrackCount = "Digital Media", len(digital.Media[0].Tracks)
	for i := range digital.Media[0].Tracks {
		track := &digital.Media[0].Tracks[i]
		track.ID, track.RecordingID, track.Title = uuid.New(), uuid.New(), fmt.Sprintf("曲%d", i+1)
	}
	_, err = f.writer.ApplyLinks(ctx, curation.LinkRequest{
		ReleaseID: releaseID, ExternalSource: "musicbrainz", Method: "search", Confidence: "certain", Key: uuid.New(),
		Source: curation.Source{Kind: "source", Provider: "musicbrainz", Basis: "合成规则 113 对应"},
		Links:  []curation.LinkIntent{{ObjectType: "release_group_match", ObjectID: releaseID, ExternalID: digital.Group.ID}},
		CheckEvidence: func(context.Context, *sql.Tx) error {
			return nil
		},
	})
	requirePendingRefreshOK(t, err)
	requirePendingRefreshOK(t, curation.SaveReleaseMatchResult(ctx, f.db, releaseID, curation.ReleaseMatchResult{
		Source: "musicbrainz", Status: "matched", CheckedAt: &oldChecked, AcceptedDifferences: []string{"barcode_mismatch"},
		MultipleEditions: true,
	}))
	next := oldChecked.Add(editionReviewInterval)
	state := curation.WorkState{
		Subject: "release", TargetID: releaseID, Status: "matched", RuleVersion: oldVersion, MatchRuleVersion: oldVersion,
		Generation: generation, NextAttemptAt: &next, Result: jsonValue(map[string]any{
			"method": "search", "level": "release_group", "accepted_differences": []string{"barcode_mismatch"},
			"track_fields": "done", "artist_links": "done", "release_merge": "done",
		}),
	}
	ids := []string{releaseID}
	before, err := f.writer.LoadCurationEvidence(ctx, ids)
	requirePendingRefreshOK(t, err)
	e := before[releaseID]
	if e.ExternalID != "" || e.ReleaseGroupMatchID != digital.Group.ID ||
		!slices.Equal(e.Barcodes, []string{localBarcode}) || !slices.Equal(e.BarcodeAuthenticity, []metadata.Authenticity{metadata.Real}) {
		t.Fatalf("规则 113 样本应只有组级对应和真实 14 位条码，实际发行 %q、组级对应 %q、条码 %v、可信性 %v",
			e.ExternalID, e.ReleaseGroupMatchID, e.Barcodes, e.BarcodeAuthenticity)
	}
	releaseInputs(e).record(&state)
	requirePendingRefreshOK(t, curation.SaveWorkState(ctx, f.db, state))

	finder := &editionQueryFixture{byBarcode: editionPage(digital)}
	gate := curation.NewSources(f.db, curation.SourceRegistration{
		Declaration: musicbrainz.Declaration(), Releases: finder, Recordings: finder,
	})
	w := NewWorker(f.db, f.writer, gate, func(context.Context) (bool, error) { return false, nil }, nil,
		Options{Now: func() time.Time { return now }})
	requirePendingRefreshOK(t, w.refreshQueueProjection(ctx))
	queued := testQueueWorkState(t, w, "release", releaseID)
	if queued.MatchRuleVersion != oldVersion || queued.RequeryMatchVersion != newVersion {
		t.Fatalf("规则 %d 应登记组级对应的重查，实际 %+v", newVersion, queued)
	}
	requirePendingRefreshOK(t, w.drainQueues(ctx, []string{"release"}))

	after, err := f.writer.LoadCurationEvidence(ctx, ids)
	requirePendingRefreshOK(t, err)
	e = after[releaseID]
	if e.ExternalID != digital.ID || e.ExternalGroupID != digital.Group.ID || e.ReleaseGroupMatchID != "" {
		t.Fatalf("应认到同组确切数字版 %q，实际发行 %q、外部组 %q、组级对应 %q",
			digital.ID, e.ExternalID, e.ExternalGroupID, e.ReleaseGroupMatchID)
	}
	state = testQueueWorkState(t, w, "release", releaseID)
	if state.Status != "matched" || state.MatchRuleVersion != newVersion || state.RequeryMatchVersion != 0 || state.Generation != generation+1 {
		t.Fatalf("规则 %d 重查完成状态不符，实际 %+v", newVersion, state)
	}
	var persisted bool
	requirePendingRefreshOK(t, f.db.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT FROM curation_edition_matches e JOIN curation_release_match_results r ON r.release_id=e.release_id
		WHERE e.release_id=$1 AND e.external_id=$2 AND e.level='release' AND NOT e.version_uncertain
		  AND r.source='musicbrainz' AND r.status='matched' AND r.checked_at=$3
		  AND r.accepted_differences='{}' AND r.conflicts='{}' AND NOT r.multiple_editions)`,
		releaseID, digital.ID, now).Scan(&persisted))
	if !persisted {
		t.Fatal("应保存确切版本的新核对结果并清除条码差异")
	}
}
