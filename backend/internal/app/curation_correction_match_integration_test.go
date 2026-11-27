package app

import (
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestPostgreSQLCorrectionIdentifiersEnterProgramLookup(t *testing.T) {
	for _, field := range []string{"barcode", "catalog_number"} {
		t.Run(field, func(t *testing.T) {
			f := newProgramFixture(t)
			f.enable(t)
			mustExec(t, f.application, `UPDATE tracks SET source_status='missing'`)
			remote := programAlbum("合成编号专辑", "合成艺人")
			value, method := remote.Barcode, "ReleasesByBarcode"
			if field == "catalog_number" {
				value, method = remote.Labels[0].CatalogNumber, "ReleasesByCatalog"
			}
			release, track := seedCorrectionRelease(t, f.application, f.rootID, "合成编号 ["+value+"]", remote.Title)
			mustExec(t, f.application, `UPDATE tracks SET duration_seconds=100 WHERE id=$1`, track)
			if field == "catalog_number" {
				mustExec(t, f.application, `UPDATE releases SET label=$2 WHERE id=$1`, release, remote.Labels[0].Name)
				f.source.catalog[value+"/"+remote.Labels[0].Name] = []sources.Release{{ID: remote.ID}}
			} else {
				f.source.barcode[value] = []sources.Release{{ID: remote.ID}}
			}
			f.source.releases[remote.ID] = remote
			projectCorrections(t, f.application, release)
			run, item := claimCorrection(t, f.writer)
			segment := 0
			completeCorrection(t, f.curationFixture, run, f.batch(t, "model"), item, curation.FillField{
				Target: release, Field: field, Value: value,
				Source: curation.FillCitation{File: item.Releases[0].Files[0].ID, Segment: &segment, Quote: "[" + value + "]"},
			})
			b3RequireCount(t, f.application, 1, `SELECT count(*) FROM curation_correction_values WHERE release_id=$1 AND field=$2`, release, field)
			f.run(t)
			f.assertRelease(t, release, "matched", field)
			f.assertCount(t, 1, `SELECT count(*) FROM external_links WHERE object_id=$1 AND object_type='release' AND external_id=$2`, release, remote.ID)
			calls := f.source.callCount(method)
			if calls == 0 {
				t.Fatalf("未使用修正编号查询 %s", method)
			}
			f.clock.advance(t, time.Minute)
			if f.source.callCount(method) != calls {
				t.Fatalf("接管修正值后的队列重复查询 %s", method)
			}
		})
	}
}
