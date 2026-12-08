package artwork_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/artwork"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/catalog/testsupport"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

func TestPostgreSQLScanFeedbackArtworkChanges(t *testing.T) {
	ctx := context.Background()
	db, err := postgres.Open(ctx, postgrestest.NewSchema(t, "artwork_feedback_"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	root, track := uuid.New(), uuid.New()
	exec(`INSERT INTO library_roots(id,path) VALUES($1,'/synthetic')`, root)
	if err := testsupport.SetArtistProjectionVersionCurrent(ctx, db); err != nil {
		t.Fatal(err)
	}
	store := artwork.NewStore(t.TempDir())
	data := []byte{'G', 'I', 'F', '8', '9', 'a', 1, 0, 1, 0}
	newScan := func() (string, *ingest.ScanFeedback) {
		id := uuid.New()
		exec(`INSERT INTO scan_runs(id,status,started_at) VALUES($1,'running',NOW())`, id)
		return id, ingest.NewScanFeedback(id)
	}
	var release string
	observation := ingest.SourceObservation{RelativePath: "album/a.flac", Album: "Album", Title: "Track", Artist: "Artist", DiscNumber: 1, TrackNumber: 1, SourceKind: "flac_vorbis_comment"}
	write := func(id string, f *ingest.ScanFeedback, data []byte, invalid bool) (err error) {
		if err = ingest.StageObservation(ctx, db, id, root, observation); err != nil {
			return err
		}
		if release == "" {
			exec(`UPDATE scan_observations SET planned=true WHERE scan_run_id=$1`, id)
		} else {
			exec(`UPDATE scan_observations SET planned=true,planned_track_id=$2,planned_release_id=$3 WHERE scan_run_id=$1`, id, track, release)
		}
		var stored artwork.Stored
		if len(data) > 0 {
			stored, err = store.Prepare(data)
			if err != nil {
				return err
			}
		}
		var binding artwork.Binding
		committed := false
		defer func() { err = errors.Join(err, store.CleanupBinding(ctx, db, stored, binding, committed)) }()
		candidate := ingest.OrganizeObservations([]ingest.SourceObservation{observation})[0]
		batch, err := ingest.BeginCandidateBatch(ctx, db, id, root, f, []ingest.BatchCandidate{{CandidateWrite: ingest.PrepareCandidate(candidate, nil)}})
		if err != nil {
			return err
		}
		defer batch.Rollback()
		saved, err := batch.Persist(ctx, 0, func(tx *sql.Tx, releaseID string) error {
			if invalid {
				releaseID = uuid.New()
			}
			var e error
			binding, e = store.Bind(ctx, tx, releaseID, stored, "embedded")
			return e
		})
		if err != nil {
			return err
		}
		if err = batch.Finish(ctx); err != nil {
			return err
		}
		committed = true
		release = saved
		return db.QueryRow(`SELECT id FROM tracks WHERE source_root_id=$1`, root).Scan(&track)
	}
	initial, _ := newScan()
	if err := write(initial, nil, nil, false); err != nil {
		t.Fatal(err)
	}
	summarize := func(id string) ingest.ScanChangeSummary {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		summary, err := ingest.SummarizeScanChanges(ctx, tx, id)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return summary
	}
	for _, step := range []struct {
		name   string
		remove bool
		want   int64
	}{{"add", false, 1}, {"same", false, 0}, {"remove", true, 1}, {"already absent", true, 0}} {
		t.Run(step.name, func(t *testing.T) {
			id, f := newScan()
			var err error
			if step.remove {
				err = write(id, f, nil, false)
			} else {
				err = write(id, f, data, false)
			}
			if err != nil {
				t.Fatal(err)
			}
			if f.Broken() {
				t.Fatal(f.Err())
			}
			got := summarize(id)
			if got.Albums.Updated != step.want || got.Tracks != (ingest.ChangeCounts{}) {
				t.Fatalf("summary: %+v", got)
			}
		})
	}
	t.Run("record failure does not rollback artwork", func(t *testing.T) {
		exec(`CREATE FUNCTION reject_artwork_feedback() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'feedback fault'; END $$`)
		exec(`CREATE TRIGGER reject_artwork_feedback BEFORE INSERT ON scan_catalog_changes FOR EACH ROW EXECUTE FUNCTION reject_artwork_feedback()`)
		id, f := newScan()
		if err := write(id, f, data, false); err != nil {
			t.Fatal(err)
		}
		if !f.Broken() {
			t.Fatal("feedback did not break")
		}
		var resourceID string
		if err := db.QueryRow(`SELECT storage_key FROM release_artworks WHERE release_id=$1`, release).Scan(&resourceID); err != nil {
			t.Fatal(err)
		}
		resource, err := store.Lookup(ctx, db, resourceID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Read(resource); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("core failure cleans unreferenced file", func(t *testing.T) {
		id, f := newScan()
		different := append(append([]byte(nil), data...), byte(99))
		if err := write(id, f, different, true); err == nil {
			t.Fatal("missing release accepted")
		}
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM release_artworks`).Scan(&count); err != nil && err != sql.ErrNoRows {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatalf("associations=%d", count)
		}
	})
}
