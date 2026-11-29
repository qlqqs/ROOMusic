package program

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func sharedBarcodeEditions() (catalog.CurationEvidence, sources.Release, sources.Release) {
	e, first := b3Album(5)
	first.ID, first.Barcode, first.Complete = "cd-edition", "4573697695614", true
	first.Media[0].TrackCount = len(e.Tracks)
	second := first
	second.ID = "other-edition"
	second.Media = slices.Clone(first.Media)
	e.Barcodes = []string{first.Barcode}
	e.BarcodeAuthenticity = []metadata.Authenticity{metadata.Real}
	return e, first, second
}

func TestAlbumSharedBarcodeUsesEditionEvidence(t *testing.T) {
	t.Run("扫描介质唯一", func(t *testing.T) {
		e, cd, digital := sharedBarcodeEditions()
		e.MediaType, digital.Media[0].Format = "CD", "Digital Media"
		got := DecideAlbum(e, "barcode", []sources.Release{digital, cd})
		wantSoftAlbumMatch(t, got, "release", cd.ID)
		if got.reviewEdition() || got.MultipleEditions || len(got.Pairs) != len(e.Tracks) {
			t.Fatalf("CD 版应有完整配对且无版本存疑，实际 %+v", got)
		}
	})
	t.Run("真实目录号唯一", func(t *testing.T) {
		e, other, preferred := sharedBarcodeEditions()
		e.CatalogNumber = "FBAC-274"
		e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real}
		other.Labels = nil
		preferred.Labels = []sources.Label{{Name: e.Label, CatalogNumber: e.CatalogNumber}}
		got := DecideAlbum(e, "barcode", []sources.Release{other, preferred})
		wantSoftAlbumMatch(t, got, "release", preferred.ID)
	})
	t.Run("条码目录号和介质相同", func(t *testing.T) {
		e, first, second := sharedBarcodeEditions()
		e.MediaType, e.CatalogNumber = "CD", first.Labels[0].CatalogNumber
		e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real}
		got := DecideAlbum(e, "barcode", []sources.Release{first, second})
		wantSoftAlbumMatch(t, got, "release_group", first.Group.ID)
		if !got.MultipleEditions {
			t.Fatal("两版均通过，应该保留多版标记")
		}
	})
}

func TestSearchAlbumSharedBarcodeVerifiesEditionDetails(t *testing.T) {
	e, cd, digital := sharedBarcodeEditions()
	e.ModelVersionClues.Medium = "CD"
	digital.Media[0].Format = "Digital Media"
	finder := &b3MatchFinder{releases: map[string]sources.Release{cd.ID: cd, digital.ID: digital}}
	summaries := []sources.Release{digital, cd}
	for i := range summaries {
		summaries[i].Complete = false
		summaries[i].Media = slices.Clone(summaries[i].Media)
		summaries[i].Media[0].Tracks = nil
	}
	got, err := decideSearchAlbum(t.Context(), e, albumPageResult(editionPage(summaries...), false),
		&searchDetails{finder: finder, attempted: map[string]bool{}})
	if err != nil {
		t.Fatal(err)
	}
	wantSoftAlbumMatch(t, got, "release", cd.ID)
	if len(got.Pairs) != len(e.Tracks) {
		t.Fatalf("搜索摘要应继续核对完整录音曲表，实际配对 %v", got.Pairs)
	}
}

func TestCheckModelEditionsSharedBarcode(t *testing.T) {
	for _, unique := range []bool{true, false} {
		name := "同号同介质仍认组"
		if unique {
			name = "目录号唯一保留点名版"
		}
		t.Run(name, func(t *testing.T) {
			e, selected, other := sharedBarcodeEditions()
			e.MediaType, e.CatalogNumber = "CD", selected.Labels[0].CatalogNumber
			e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real}
			if unique {
				other.Labels = nil
			}
			finder := &b3MatchFinder{releases: map[string]sources.Release{selected.ID: selected, other.ID: other}}
			db := sql.OpenDB(selectedSourceSettings{})
			t.Cleanup(func() {
				if err := db.Close(); err != nil {
					t.Error(err)
				}
			})
			gate := curation.NewSources(db, curation.SourceRegistration{Declaration: musicbrainz.Declaration(), Releases: finder})
			matcher := NewModelMatcher(db, nil, gate)
			ctx := curation.WithManualSourceActor(t.Context(), "admin")
			match := DecideAlbum(e, "model", []sources.Release{selected})
			wantSoftAlbumMatch(t, match, "release", selected.ID)
			match.Verification = match.Candidates[0].Verification

			got, err := matcher.checkModelEditions(ctx, e, curation.PendingItem{}, match)
			if err != nil {
				t.Fatal(err)
			}
			if unique {
				wantSoftAlbumMatch(t, got, "release", selected.ID)
			} else {
				wantSoftAlbumMatch(t, got, "release_group", selected.Group.ID)
				if !got.MultipleEditions {
					t.Fatal("复核后仍有两版应保留多版标记")
				}
			}
		})
	}
}
