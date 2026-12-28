package program

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/sources"
)

func TestCatalogNumberComparison114(t *testing.T) {
	for _, tc := range []struct {
		left, right string
		want        bool
	}{
		{"H-011", "h 011", true},
		{"H-011", "H.0/11", true},
		{"h 011", "H.0/11", true},
		{"ＳＲＣＬ－１１４１３", "SRCL-11413", true},
		{"SRCL-11413", "SRCL-11414", false},
		{"SRCL-11413", "SRCL-11431", false},
		{"H:011", "H+011", false},
	} {
		t.Run(tc.left+"_"+tc.right, func(t *testing.T) {
			if got := catalogNumberKey(tc.left) == catalogNumberKey(tc.right); got != tc.want {
				t.Fatalf("设计 1.14：目录号是否相同 = %t，期望 %t", got, tc.want)
			}
		})
	}
}

func TestLabelCompanyTerms115(t *testing.T) {
	for _, tc := range []struct {
		left, right string
		want        bool
	}{
		{"雨林", "雨林音乐制作有限公司", true},
		{"Sony", "Sony Music Entertainment, Inc.", true},
		{"ポニーキャニオン", "株式会社ポニーキャニオン", true},
		{"EMI", "EMI-Manhattan Records", false},
		{"Victor", "JVC Victor", false},
		{"Poly", "Polyco", false},
		{"Music, Inc.", "Records LLC", false},
		{"有限公司", "株式会社", false},
		{"", "", false},
	} {
		t.Run(tc.left+"_"+tc.right, func(t *testing.T) {
			if got := sameLabel(tc.left, tc.right); got != tc.want || sameLabel(tc.right, tc.left) != tc.want {
				t.Fatalf("设计 1.15：厂牌双向比较 = %t/%t，期望 %t", got, sameLabel(tc.right, tc.left), tc.want)
			}
		})
	}
}

func TestCatalogSearchAndComparison114115(t *testing.T) {
	e, r := b3Album(2)
	e.CatalogNumber, e.Label = "H.0/11", "雨林"
	e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real, "label": metadata.Real}
	r.Complete = true
	r.Labels = []sources.Label{{Name: "雨林音乐制作有限公司", CatalogNumber: "H-011"}}
	for i := range r.Media[0].Tracks {
		track := &r.Media[0].Tracks[i]
		track.Title = e.Tracks[i].Title
	}
	wrong := r
	wrong.ID = "separate-label-records"
	wrong.Labels = []sources.Label{{Name: "异名厂牌", CatalogNumber: "H-011"}, {Name: "雨林音乐制作有限公司", CatalogNumber: "H-012"}}
	hits, method := identifierHits(curation.ReleaseSearch{CatalogNumber: e.CatalogNumber, Label: e.Label}, []sources.Release{wrong, r})
	if method != "catalog_number" || len(hits) != 1 || hits[0].ID != r.ID {
		t.Fatalf("1.14、1.15：查询结果的目录号和厂牌须同条相符，得到 %s/%v", method, hits)
	}

	var compared comparison
	compared.compareRelease(e, "catalog_number", r)
	if !compared.labelMatch {
		t.Fatal("1.15：只差公司词的厂牌应提供正面比对证据")
	}
	f := &programSearchProbe{releasesFor: func(q curation.ReleaseSearch) []sources.Release {
		if q.CatalogNumber != e.CatalogNumber || q.Label != e.Label {
			t.Fatalf("1.14、1.15：请求应携带标签原值，得到 %+v", q)
		}
		return []sources.Release{r}
	}}
	got, err := Match(t.Context(), e, f, f)
	if err != nil {
		t.Fatal(err)
	}
	wantMatch(t, got, "matched")
	if got.Level != "release" || got.Method != "catalog_number" || got.Release == nil || got.Release.ID != r.ID ||
		slices.Contains(got.AcceptedDifferences, "catalog_mismatch") {
		t.Fatalf("1.15：雨林的目录号应直接认到版本，得到 %+v", got)
	}
}

func TestEditionReview115UsesCatalogRegardlessOfLabel(t *testing.T) {
	e, edition := b3Album(2)
	e.CatalogNumber, e.Label, e.ExternalGroupID = "H.0/11", "雨林", edition.Group.ID
	e.Authenticity = map[string]metadata.Authenticity{"catalog_number": metadata.Real, "label": metadata.Real}
	edition.Labels = []sources.Label{{CatalogNumber: "H-011", Name: "完全不同的厂牌"}}
	edition.Complete = true
	finder := &editionQueryFixture{byCatalog: editionPage(edition)}
	got, method, err := exactEdition(t.Context(), e, finder, sameGroupID)
	if err != nil || got == nil || got.ID != edition.ID || method != "catalog_number" {
		t.Fatalf("1.15：组内换版复核只需目录号精确命中，得到 %v/%s，错误 %v", got, method, err)
	}
}
