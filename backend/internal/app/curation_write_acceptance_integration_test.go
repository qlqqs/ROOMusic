package app

import (
	"path/filepath"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLCurationTrackAutoSurvivesRescan(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	app := f.application
	path := filepath.Join(app.allowedRoot, "重扫", "01.flac")
	write := func(title string) {
		writeSyntheticTrack(t, path, 72, "ALBUM=重扫", "ARTIST=本地艺人", "TITLE="+title, "TRACKNUMBER=1")
	}
	write("扫描标题")
	runScan(t, app, &f.admin)
	release := programString(t, app, `SELECT id FROM releases WHERE relative_directory='重扫'`)
	track, _ := externalTrack(t, app, release)
	op := applyTrackAuto(t, f, trackAutoRequest(track, release, "fixture", "", map[string]any{"title": "自动标题", "artist": "自动艺人"}))
	check := func(title string, titleValid bool) {
		t.Helper()
		b3RequireCount(t, app, 1, `SELECT count(*) FROM track_external_values WHERE track_id=$1 AND field='title' AND value=to_jsonb('自动标题'::text) AND operation_id=$2`, track, op)
		requireTrackAutoOwner(t, f, track, "artist", "自动艺人", op)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM track_effective WHERE id=$1 AND title=$2 AND artist='本地艺人'`, track, title)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_field_layers WHERE track_id=$1 AND layer='external' AND field='title' AND valid=$2 AND NOT shown`, track, titleValid)
		b3RequireCount(t, app, 1, `SELECT count(*) FROM catalog_field_layers WHERE track_id=$1 AND layer='external' AND field='artist' AND valid AND NOT shown`, track)
	}
	check("扫描标题", true)
	write("第二次扫描后的标题")
	runScan(t, app, &f.admin)
	b3RequireCount(t, app, 1, `SELECT count(*) FROM tracks WHERE id=$1 AND title='第二次扫描后的标题' AND source_status='present'`, track)
	check("第二次扫描后的标题", false)
}

func TestPostgreSQLCurationUnavailableReviewPreservesWrites(t *testing.T) {
	f := newSchedulerFixture(t)
	f.configure(t, &f.admin)
	item := f.verification(t, f.a)
	check := func() {
		t.Helper()
		for _, table := range []string{"operations", "(SELECT * FROM catalog_automatic_values WHERE track_id IS NULL)", "(SELECT * FROM catalog_automatic_values WHERE track_id IS NOT NULL)", "external_links"} {
			b3RequireCount(t, f.application, 0, "SELECT count(*) FROM "+table)
		}
	}
	check()
	f.enable(t)
	f.next(t, false).keepName(t, item.ID, "保留原名")
	modelWaitResolution(t, f, item.ID, "kept")
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM steward_reviews`)
	check()
}

func TestPostgreSQLCurationBatchRevertKeepsManualEdit(t *testing.T) {
	f := newCurationFixture(t)
	f.enable(t)
	before := f.apply(t, f.a, "fixture", "", map[string]any{"title": "批前标题"})
	batch := f.batch(t, "program")
	op := f.apply(t, f.a, "fixture", batch, map[string]any{"title": "批内标题"})
	requireCurationOK(t, f.writer.CloseBatch(t.Context(), batch))
	manual, rev := f.correct(t, f.a, 1, map[string]any{"title": setChange("人工标题")})
	result := f.scope(t, curation.Scope{Kind: "batch", ID: batch}, "", uuid.New(), uuid.New())
	if result.Reverted != 1 || len(result.Skipped) != 0 || result.NextCursor != nil {
		t.Fatalf("按批撤销结果 %+v", result)
	}
	f.textOwner(t, "title", "批前标题", before)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, op)
	b3RequireCount(t, f.application, 0, `SELECT count(*) FROM operations WHERE reverts_operation_id=$1`, manual)
	b3RequireCount(t, f.application, 1, `SELECT count(*) FROM release_effective WHERE id=$1 AND title='人工标题' AND edit_revision=$2`, f.a, rev)
}
