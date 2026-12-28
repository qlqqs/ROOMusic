package ingest

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/projections"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
)

// 300 张发行跨三块刷新。前后两块互相提供对方角色署名是否拆开的依据：
// 主署名在上次发布后变过，先刷新的块读到的是旧依据，全部写完后要再核对。
func TestPostgreSQLScanMissingChunksMatchSingleRefresh(t *testing.T) {
	const albums = 2*missingReleaseRefreshChunk + 44
	f := newProjectionFixture(t)
	db, ctx := f.db, t.Context()
	feedbackExec(t, db, `WITH albums AS (
		SELECT n,('10000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid AS id FROM generate_series(1,$1::int) n
	), groups AS (INSERT INTO release_groups(id) SELECT id FROM albums
	), added AS (INSERT INTO releases(id,group_id,title,artist,source_root_id) SELECT id,id,'专辑 '||n,'Artist',$2 FROM albums
	), discs AS (INSERT INTO media(id,release_id,position) SELECT id,id,1 FROM albums)
	INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,observed_at)
	SELECT ('20000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid,id,1,'曲目 '||n,'Artist',$2,n||'/01.flac',now()-interval '1 hour' FROM albums`, albums, f.root)
	// 每个组合各有一张发行在首块、一张在末块带作曲署名，整体艺名由另一端的发行提供或撤下。
	setMain := func(n int, name string) {
		feedbackExec(t, db, `UPDATE releases SET artist=$2 WHERE id=('10000000-0000-4000-8000-'||lpad($1::int::text,12,'0'))::uuid`, n, name)
		feedbackExec(t, db, `UPDATE tracks SET artist=$2 WHERE id=('20000000-0000-4000-8000-'||lpad($1::int::text,12,'0'))::uuid`, n, name)
	}
	for _, credit := range []struct {
		n    int
		name string
	}{{1, "Aster & Brook"}, {2, "Cedar & Dune"}, {298, "Elm & Fern"}, {299, "Grove & Heath"}} {
		feedbackExec(t, db, `INSERT INTO track_credits(track_id,role,name,position)
			VALUES(('20000000-0000-4000-8000-'||lpad($1::int::text,12,'0'))::uuid,'composer',$2,1)`, credit.n, credit.name)
	}
	setMain(290, "Aster & Brook")
	setMain(10, "Elm & Fern")
	f.publishSetup()
	setMain(290, "Artist")
	setMain(291, "Cedar & Dune")
	setMain(10, "Artist")
	setMain(11, "Grove & Heath")

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	composers := func() map[string][]string {
		out := map[string][]string{}
		for _, n := range []string{"1", "2", "298", "299"} {
			out[n] = projectionStrings(t, tx, `SELECT n.spelling FROM artist_effective_credits c JOIN artist_names n ON n.id=c.name_id
				JOIN tracks t ON t.id=c.track_id WHERE c.role='composer' AND t.relative_path=$1||'/01.flac' ORDER BY c.position`, n)
		}
		return out
	}
	run := func(refresh func(*sql.Tx) error) ([]string, map[string][]string) {
		t.Helper()
		feedbackExec(t, tx, `SAVEPOINT compare`)
		if err := refresh(tx); err != nil {
			t.Fatal(err)
		}
		rows, names := projectionBusinessRows(t, tx), composers()
		feedbackExec(t, tx, `ROLLBACK TO SAVEPOINT compare`)
		return rows, names
	}
	want, wantNames := run(func(tx *sql.Tx) error {
		if err := LockProjectionWrites(ctx, tx); err != nil {
			return err
		}
		feedbackExec(t, tx, `UPDATE tracks SET source_status='missing'`)
		if err := searchindex.RefreshTrackVisibility(ctx, tx, projectionStrings(t, tx, `SELECT id::text FROM tracks ORDER BY id`)); err != nil {
			return err
		}
		ids := projectionStrings(t, tx, `SELECT id::text FROM releases ORDER BY id`)
		return projections.Refresh(ctx, tx, projections.Changes{Releases: ids, ArtistReleases: ids})
	})
	scan := feedbackRun(t, db)
	got, names := run(func(tx *sql.Tx) error { return MarkMissingSourcesWithFeedback(ctx, tx, scan, []string{f.root}, nil) })
	for n, expected := range map[string][]string{"1": {"Aster", "Brook"}, "2": {"Cedar & Dune"}, "298": {"Elm", "Fern"}, "299": {"Grove & Heath"}} {
		if !slices.Equal(wantNames[n], expected) {
			t.Fatalf("夹具有误：一次刷新时发行 %s 的作曲为 %q，期望 %q", n, wantNames[n], expected)
		}
		if !slices.Equal(names[n], expected) {
			t.Errorf("分块刷新后发行 %s 的作曲为 %q，期望 %q", n, names[n], expected)
		}
	}
	if !slices.Equal(got, want) {
		for i := range min(len(got), len(want)) {
			if got[i] != want[i] {
				t.Fatalf("投影共 %d 行，一次刷新 %d 行，首处差异\n分块 %s\n一次 %s", len(got), len(want), got[i], want[i])
			}
		}
		t.Fatalf("投影共 %d 行，一次刷新 %d 行", len(got), len(want))
	}
}
