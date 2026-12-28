package program

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

type editionQueryFixture struct {
	b3MatchFinder
	byBarcode, byCatalog curation.ReleasePage
	byName               func(curation.ReleaseSearch) curation.ReleasePage
	lookups              []string
	queryError           error
	queryErrorAt         int
}

func (f *editionQueryFixture) SearchReleasePage(_ context.Context, q curation.ReleaseSearch) (curation.ReleasePage, error) {
	err := f.queryError
	if f.queryErrorAt > 0 && len(f.lookups)+1 != f.queryErrorAt {
		err = nil
	}
	if q.Title != "" && f.byName != nil {
		f.lookups = append(f.lookups, "name:"+q.Title)
		return f.byName(q), err
	}
	if len(q.Barcodes) != 0 {
		f.lookups = append(f.lookups, "barcode")
		return f.byBarcode, err
	}
	f.lookups = append(f.lookups, "catalog_number")
	return f.byCatalog, err
}

func editionPage(rows ...sources.Release) curation.ReleasePage {
	count, offset := len(rows), 0
	return curation.ReleasePage{Items: rows, PageInfo: curation.PageInfo{Count: &count, Offset: &offset, Returned: count, Limit: 100, Complete: true}}
}

func sameGroupID(linked, found string) (bool, error) { return linked == found, nil }

func TestExactEditionLocalIdentifiers(t *testing.T) {
	for _, tc := range []struct {
		name, method string
		lookups      []string
		wantErr      error
	}{
		{name: "真实条码并读取版本详情", method: "barcode", lookups: []string{"barcode"}},
		{name: "真实目录号", method: "catalog_number", lookups: []string{"catalog_number"}},
		{name: "两个编号指同版", method: "barcode", lookups: []string{"barcode", "catalog_number"}},
		{name: "两个编号指向不同版本", lookups: []string{"barcode", "catalog_number"}},
		{name: "占位条码和推断目录号"},
		{name: "推断条码和占位目录号"},
		{name: "精确编号跨发行组", lookups: []string{"barcode"}},
		{name: "同组两个精确命中", lookups: []string{"barcode"}},
		{name: "截断结果", lookups: []string{"barcode"}},
		{name: "条码空页仍有未返回候选", lookups: []string{"barcode"}},
		{name: "目录号空页仍有未返回候选", lookups: []string{"barcode", "catalog_number"}},
		{name: "来源请求失败", lookups: []string{"barcode"}, wantErr: sources.ErrUnavailable},
		{name: "详情结构不完整", lookups: []string{"barcode"}, wantErr: sources.ErrInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, edition := pairedAlbum(2)
			edition.Complete = true
			e := catalog.CurationEvidence{
				ExternalGroupID: edition.Group.ID,
				Barcodes:        []string{edition.Barcode}, BarcodeAuthenticity: []metadata.Authenticity{metadata.Real},
			}
			finder := &editionQueryFixture{
				b3MatchFinder: b3MatchFinder{releases: map[string]sources.Release{edition.ID: edition}},
				byBarcode:     editionPage(edition), byCatalog: editionPage(edition),
			}
			alternate := edition
			alternate.ID = "alternate"
			detailRead := false
			switch tc.name {
			case "真实条码并读取版本详情":
				finder.byBarcode = editionPage(sources.Release{ID: edition.ID, Group: edition.Group})
				detailRead = true
			case "真实目录号":
				e.Barcodes = nil
				e.CatalogNumber = edition.Labels[0].CatalogNumber
				e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real}
			case "两个编号指同版", "两个编号指向不同版本":
				e.CatalogNumber = edition.Labels[0].CatalogNumber
				e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real}
				if tc.method == "" {
					finder.byCatalog = editionPage(alternate)
				}
			case "占位条码和推断目录号":
				e.BarcodeAuthenticity[0] = metadata.Placeholder
				e.CatalogNumber = edition.Labels[0].CatalogNumber
				e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Inferred}
			case "推断条码和占位目录号":
				e.BarcodeAuthenticity[0] = metadata.Inferred
				e.CatalogNumber = edition.Labels[0].CatalogNumber
				e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Placeholder}
			case "精确编号跨发行组":
				alternate.Group.ID = "different"
				finder.byBarcode = editionPage(alternate)
			case "同组两个精确命中":
				finder.byBarcode = editionPage(edition, alternate)
			case "截断结果":
				count := 2
				finder.byBarcode.Count, finder.byBarcode.Complete = &count, false
			case "条码空页仍有未返回候选", "目录号空页仍有未返回候选":
				e.ExternalID = "current-edition"
				e.CatalogNumber = edition.Labels[0].CatalogNumber
				e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real}
				count, offset := 2, 0
				incomplete := curation.ReleasePage{PageInfo: curation.PageInfo{Count: &count, Offset: &offset, Limit: 100}}
				if tc.name == "条码空页仍有未返回候选" {
					finder.byBarcode = incomplete
				} else {
					finder.byCatalog = incomplete
				}
			case "来源请求失败":
				finder.queryError = tc.wantErr
			case "详情结构不完整":
				bad := edition
				bad.Media = nil
				finder.byBarcode = editionPage(bad)
				finder.releases[bad.ID] = bad
				detailRead = true
			}
			got, method, err := exactEdition(t.Context(), e, finder, sameGroupID)
			if !errors.Is(err, tc.wantErr) || method != tc.method || (got != nil) != (tc.method != "") ||
				got != nil && got.ID != edition.ID || !reflect.DeepEqual(finder.lookups, tc.lookups) ||
				(len(finder.releaseReads) == 1 && finder.releaseReads[0] == edition.ID) != detailRead {
				t.Fatalf("换版候选 %+v，方法 %q，错误 %v，查询 %v，详情 %v", got, method, err, finder.lookups, finder.releaseReads)
			}
		})
	}
}
