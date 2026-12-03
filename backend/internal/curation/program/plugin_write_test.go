package program

import (
	"encoding/json"
	"maps"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestPluginReleaseFields(t *testing.T) {
	release := &sources.Release{
		Title: "Archive Sessions", Artists: []sources.Credit{{Name: "Archive Ensemble"}},
		Date: "2024-08", Genres: []string{"Folk"}, Group: sources.Group{PrimaryType: "Album"},
		Labels: []sources.Label{{Name: "Archive Records", CatalogNumber: "SYN-24"}}, Barcode: "0012345678905",
	}
	editionIndependent := map[string]catalog.CorrectionIntent{
		"album_artist": {Mode: catalog.CorrectionSet, Value: "Archive Ensemble"},
		"year":         {Mode: catalog.CorrectionSet, Value: 2024},
		"genre":        {Mode: catalog.CorrectionSet, Value: []string{"Folk"}},
	}
	full := maps.Clone(editionIndependent)
	maps.Copy(full, map[string]catalog.CorrectionIntent{
		"title":          {Mode: catalog.CorrectionSet, Value: "Archive Sessions"},
		"album_type":     {Mode: catalog.CorrectionSet, Value: []string{"Album"}},
		"label":          {Mode: catalog.CorrectionSet, Value: "Archive Records"},
		"catalog_number": {Mode: catalog.CorrectionSet, Value: "SYN-24"},
		"barcode":        {Mode: catalog.CorrectionSet, Value: "0012345678905"},
	})
	for _, tc := range []struct {
		name             string
		evidence         catalog.CurationEvidence
		multipleEditions bool
		want             map[string]catalog.CorrectionIntent
	}{
		{"版本存疑只补三个字段", catalog.CurationEvidence{TitlePlaceholder: true}, true, editionIndependent},
		{"版本确定按 D3 补齐", catalog.CurationEvidence{TitlePlaceholder: true}, false, full},
		{
			name: "保留本地字段",
			evidence: catalog.CurationEvidence{
				Title: "Local Sessions", AlbumArtist: "Local Ensemble", Year: 2023, Genres: []string{"Jazz"},
				Label: "Local Records", CatalogNumber: "LOCAL-23", Barcodes: []string{"0012345678906"},
				FieldInputs: map[string]json.RawMessage{"album_type": json.RawMessage(`["EP"]`)},
			},
			want: map[string]catalog.CorrectionIntent{},
		},
		{
			name:             "保留人工修正",
			evidence:         catalog.CurationEvidence{Corrected: map[string]bool{"album_artist": true, "genre": true}},
			multipleEditions: true,
			want:             map[string]catalog.CorrectionIntent{"year": editionIndependent["year"]},
		},
		{
			name:             "保留自动层写入",
			evidence:         catalog.CurationEvidence{Automatic: map[string]bool{"year": true, "genre": true}},
			multipleEditions: true,
			want:             map[string]catalog.CorrectionIntent{"album_artist": editionIndependent["album_artist"]},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := pluginReleaseFields(tc.evidence, MatchResult{Release: release, MultipleEditions: tc.multipleEditions})
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("插件补全字段 = %+v，期望 %+v", got, tc.want)
			}
		})
	}
}
