package upstreammock

import (
	"encoding/json"
	"net/url"
	"reflect"
	"testing"
)

func TestMockMusicBrainzReleaseFieldIncludes(t *testing.T) {
	mock, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	release := mock.data.Releases[0]
	mock.data.Groups[0].SecondaryTypes = []string{"Live", "Compilation"}
	recording := &mock.data.Recordings[0]
	recording.Related = []struct{ Type, Recording string }{{Type: "remix", Recording: mock.data.Recordings[1].ID}}
	entity := "release/" + release.ID

	for _, tc := range []struct {
		name, inc string
		want      []mockMusicBrainzField
	}{
		{
			name: "full",
			inc:  "recordings release-groups genres tags recording-level-rels work-rels work-level-rels artist-rels recording-rels",
			want: []mockMusicBrainzField{
				{"packaging", `"Jewel Case"`},
				{"text-representation", `{"language":"zho","script":"Hans"}`},
				{"genres", `[{"count":1,"name":"folk"}]`},
				{"tags", `[{"count":1,"name":"coastal"}]`},
				{"release-group", `{"id":"20000000-0000-4000-8000-000000000001",
					"title":"潮线以北","primary-type":"Album","first-release-date":"2021-05-14",
					"secondary-types":["Live","Compilation"]}`},
			},
		},
		{
			name: "without_optional_includes",
			inc:  "recordings",
			// packaging 与 text-representation 是 MusicBrainz 发行查询的基础字段，不受 inc 控制。
			want: []mockMusicBrainzField{
				{"packaging", `"Jewel Case"`},
				{"text-representation", `{"language":"zho","script":"Hans"}`},
				{"genres", ""}, {"tags", ""}, {"release-group", ""},
			},
		},
		{
			name: "without_recording_level",
			inc:  "recordings work-rels work-level-rels artist-rels recording-rels",
		},
		{
			name: "without_work_level",
			inc:  "recordings recording-level-rels work-rels artist-rels",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body map[string]json.RawMessage
			readMusicBrainzMock(t, mock, entity, url.Values{"fmt": {"json"}, "inc": {tc.inc}}, &body)
			for _, field := range tc.want {
				t.Run(field.key, func(t *testing.T) {
					field.check(t, body)
				})
			}
			var media []struct {
				Tracks []struct{ Recording map[string]json.RawMessage }
			}
			if err := json.Unmarshal(body["media"], &media); err != nil {
				t.Fatal(err)
			}
			if len(media) == 0 || len(media[0].Tracks) == 0 {
				t.Fatal("recordings 应返回碟片及其曲目")
			}
			rec := media[0].Tracks[0].Recording
			switch tc.name {
			case "full":
				mockMusicBrainzField{"relations", `[
					{"type":"instrument","target-type":"artist","artist":{"id":"10000000-0000-4000-8000-000000000001","name":"纸屿"}},
					{"type":"producer","target-type":"artist","artist":{"id":"10000000-0000-4000-8000-000000000004","name":"盐风小组"}},
					{"type":"remix","target-type":"recording","recording":{"id":"40000000-0000-4000-8000-000000000002","title":"细雨码头"}},
					{"type":"performance","target-type":"work","work":{
						"id":"70000000-0000-4000-8000-000000000001","title":"潮汐信箱",
						"relations":[
							{"type":"composer","target-type":"artist","artist":{"id":"10000000-0000-4000-8000-000000000003","name":"纸屿"}},
							{"type":"lyricist","target-type":"artist","artist":{"id":"10000000-0000-4000-8000-000000000002","name":"Hollow Meridian"}},
							{"type":"arranger","target-type":"artist","artist":{"id":"10000000-0000-4000-8000-000000000004","name":"盐风小组"}}
						]}}
				]`}.check(t, rec)
			case "without_work_level":
				var rels []struct {
					Type string
					Work map[string]json.RawMessage
				}
				if err := json.Unmarshal(rec["relations"], &rels); err != nil {
					t.Fatal(err)
				}
				if len(rels) != 3 || rels[2].Type != "performance" || rels[2].Work == nil {
					t.Fatalf("期望两条录音艺人关系和一条作品关系，实际 %s", rec["relations"])
				}
				mockMusicBrainzField{"relations", ""}.check(t, rels[2].Work)
			default:
				mockMusicBrainzField{"relations", ""}.check(t, rec)
			}
		})
	}
}

type mockMusicBrainzField struct{ key, want string }

func (f mockMusicBrainzField) check(t *testing.T, object map[string]json.RawMessage) {
	t.Helper()
	raw, present := object[f.key]
	if f.want == "" {
		if present {
			t.Errorf("期望省略 %s，实际 %s", f.key, raw)
		}
		return
	}
	var got, want any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("读取 %s：%v", f.key, err)
	}
	if err := json.Unmarshal([]byte(f.want), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s 期望 %s，实际 %s", f.key, f.want, raw)
	}
}
