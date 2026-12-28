package musicbrainz_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/metadata"
	"github.com/qlqq/roomusic/backend/internal/sources/musicbrainz"
)

func TestReleaseFieldValuesMapping(t *testing.T) {
	const body = `{
	  "id":"30000000-0000-4000-8000-000000000101",
	  "title":"纸灯 (周年纪念版)",
	  "artist-credit":[{"name":"林灯","joinphrase":" & "},{"name":"方潮"}],
	  "date":"2024-02-29","country":"JP","status":"Official","barcode":"0012345678905",
	  "label-info":[
	    {"label":{"name":"北岸"},"catalog-number":"NA-02"},
	    {"label":{"name":"[no label]"},"catalog-number":"[none]"},
	    {"label":{"name":"南岸"},"catalog-number":"NA-01"},
	    {"label":{"name":"北岸"},"catalog-number":"NA-02"}
	  ],
	  "disambiguation":"  周年   纪念版  ",
	  "packaging":"Digipak","text-representation":{"language":"jpn","script":"Jpan"},
	  "genres":[{"name":"ambient"},{"name":"folk"},{"name":"ambient"}],
	  "tags":[{"name":"2020s"}],
	  "release-group":{
	    "title":"纸灯","first-release-date":"2020-02",
	    "primary-type":"Album","secondary-types":["Remix","Live","live"],
	    "genres":[{"name":"folk"},{"name":"art pop"}]
	  },
	  "relations":[{"type":"producer","artist":{"id":"release-producer","name":"发行制作人"}}],
	  "media":[
	    {"position":3,"format":"CD","discs":[{"id":"disc-3"},{"id":"disc-1"}],"tracks":[
	      {"id":"track-reprise","position":1,"number":"1","title":"纸灯（重奏）",
	       "recording":{"id":"shared-recording","title":"纸灯录音","length":183456}},
	      {"id":"track-unmapped","position":2,"number":"2","title":"未匹配的曲目"}
	    ]},
	    {"position":1,"format":"CD","discs":[{"id":"disc-1"},{"id":"disc-1"}],"tracks":[
	      {"id":"track-original","position":1,"number":"A1","title":"纸灯（开场）",
	       "artist-credit":[{"name":"潮声乐团","joinphrase":" feat. "},{"name":"林灯"}],
	       "length":182000,
	       "recording":{"id":"shared-recording","title":"纸灯录音","length":183456,
	         "isrcs":["JPAAA2400001","JPAAA2400002","JPAAA2400001"],
	         "relations":[
	           {"type":"Performer","target-credit":"小潮","artist":{"id":"performer","name":"方潮"}},
	           {"type":"performer","target-credit":"小潮","artist":{"id":"performer","name":"方潮"}},
	           {"type":"Composer","artist":{"id":"composer","name":"林灯"}},
	           {"type":"performance","work":{"id":"work-main","title":"纸灯作品","relations":[
	             {"type":"composer","artist":{"id":"composer","name":"林灯"}},
	             {"type":"LYRICIST","artist":{"name":"笔名"}},
	             {"type":"lyricist","artist":{"name":"笔名"}}
	           ]}},
	           {"type":"performance","work":{"id":"work-interlude","title":"间奏"}}
	         ]}}
	    ]},
	    {"position":2,"format":null,"tracks":[]}
	  ]
	}`
	rows, err := musicbrainz.ReleaseFieldValues(json.RawMessage(body), map[string]string{
		"track-original": "local-original", "track-reprise": "local-reprise",
		"shared-recording": "wrong-local-track",
	}, catalog.NormalizeAlbumTypes, metadata.MissingLabelValue)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		object, track string
		fields        []expectedMusicBrainzField
	}{
		{"release", "", []expectedMusicBrainzField{
			{"title", `"纸灯 (周年纪念版)"`},
			{"album_artist", `"林灯 & 方潮"`},
			{"release_date", `"2024-02-29"`},
			{"year", `2024`},
			{"country", `"JP"`},
			{"status", `"Official"`},
			{"barcode", `"0012345678905"`},
			{"label", `"北岸; 南岸"`},
			{"catalog_number", `"NA-02; NA-01"`},
			{"packaging", `"Digipak"`},
			{"language", `"jpn"`},
			{"script", `"Jpan"`},
			{"genre", `["ambient","folk","art pop"]`},
			{"album_types", `["Album","Live","Remix"]`},
			{"release_group_title", `"纸灯"`},
			{"first_release_date", `"2020-02"`},
			{"media_formats", `["CD","","CD"]`},
			{"disc_ids", `["disc-1","disc-3"]`},
			{"edition", `"周年 纪念版"`},
		}},
		{"track", "local-original", []expectedMusicBrainzField{
			{"title", `"纸灯（开场）"`},
			{"artist", `"潮声乐团 feat. 林灯"`},
			{"duration_ms", `182000`},
			{"track_number", `"A1"`},
			{"disc_number", `1`},
			{"isrc", `["JPAAA2400001","JPAAA2400002"]`},
			{"recording_title", `"纸灯录音"`},
			{"role_credits", `[
				{"role":"performer","name":"小潮","mbid":"performer"},
				{"role":"composer","name":"林灯","mbid":"composer"},
				{"role":"lyricist","name":"笔名"}
			]`},
			{"works", `[
				{"title":"纸灯作品","mbid":"work-main","credits":[
					{"role":"composer","name":"林灯","mbid":"composer"},
					{"role":"lyricist","name":"笔名"}
				]},
				{"title":"间奏","mbid":"work-interlude","credits":[]}
			]`},
		}},
		{"track", "local-reprise", []expectedMusicBrainzField{
			{"title", `"纸灯（重奏）"`},
			{"duration_ms", `183456`},
			{"track_number", `"1"`},
			{"disc_number", `3`},
			{"recording_title", `"纸灯录音"`},
		}},
	} {
		name := tc.object
		if tc.track != "" {
			name = tc.track
		}
		t.Run(name, func(t *testing.T) {
			assertMusicBrainzFields(t, rows, tc.object, tc.track, tc.fields)
		})
	}
	if len(rows) != 33 {
		t.Errorf("只应为发行和两个已对应曲位返回 33 个候选，实际 %d 个", len(rows))
	}
}

func TestReleaseFieldValuesDates(t *testing.T) {
	for _, tc := range []struct {
		name, date, jsonYear string
	}{
		{"year", "2024", "2024"},
		{"month", "2024-02", "2024"},
		{"day", "2024-02-29", "2024"},
		{"invalid_month", "2024-13", ""},
		{"invalid_day", "2023-02-29", ""},
		{"invalid_precision", "2024-2", ""},
		{"invalid_zero_year", "0000", ""},
		{"missing", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			date := fmt.Sprintf("%q", tc.date)
			body := fmt.Sprintf(`{"id":"release","date":%s,"release-group":{"first-release-date":%s}}`, date, date)
			rows, err := musicbrainz.ReleaseFieldValues(json.RawMessage(body), nil, catalog.NormalizeAlbumTypes, metadata.MissingLabelValue)
			if err != nil {
				t.Fatal(err)
			}
			var want []expectedMusicBrainzField
			if tc.jsonYear != "" {
				want = []expectedMusicBrainzField{{"release_date", date}, {"year", tc.jsonYear}, {"first_release_date", date}}
			}
			assertMusicBrainzFields(t, rows, "release", "", want)
		})
	}
}

func TestReleaseFieldValuesOmitMissing(t *testing.T) {
	const body = `{
	  "id":"release","title":" ","label-info":[{"label":{"name":"[NO LABEL]"},"catalog-number":"[NONE]"}],
	  "genres":[{"name":""}],"tags":[{"name":"synthetic"}],
	  "relations":[{"type":"producer","artist":{"id":"producer","name":"发行制作人"}}],
	  "media":[{"position":1,"format":null,"tracks":[{"id":"track","recording":{"id":"recording"}}]}]
	}`
	rows, err := musicbrainz.ReleaseFieldValues(json.RawMessage(body), map[string]string{"track": "local"}, catalog.NormalizeAlbumTypes, metadata.MissingLabelValue)
	if err != nil {
		t.Fatal(err)
	}
	assertMusicBrainzFields(t, rows, "release", "", nil)
	assertMusicBrainzFields(t, rows, "track", "local", []expectedMusicBrainzField{{"disc_number", "1"}})
}

type expectedMusicBrainzField struct {
	field, value string
}

func assertMusicBrainzFields(t *testing.T, rows []musicbrainz.FieldValue, object, trackID string, want []expectedMusicBrainzField) {
	t.Helper()
	got := make(map[string]json.RawMessage)
	for _, row := range rows {
		if row.Object != object || row.TrackID != trackID {
			continue
		}
		if _, duplicate := got[row.Field]; duplicate {
			t.Errorf("重复字段 %s", row.Field)
		}
		got[row.Field] = row.Value
	}
	for _, field := range want {
		t.Run(field.field, func(t *testing.T) {
			raw, ok := got[field.field]
			if !ok {
				t.Fatalf("缺少字段，期望 %s", field.value)
			}
			var actual, expected any
			if err := json.Unmarshal(raw, &actual); err != nil {
				t.Fatalf("候选值 %q 不是有效 JSON：%v", raw, err)
			}
			if err := json.Unmarshal([]byte(field.value), &expected); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Errorf("期望 %s，实际 %s", field.value, raw)
			}
		})
		delete(got, field.field)
	}
	for field, raw := range got {
		t.Errorf("多余字段 %s = %s", field, raw)
	}
}
