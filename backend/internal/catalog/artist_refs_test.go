package catalog

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeArtistRefs(t *testing.T) {
	ref := ArtistRef{ArtistID: "a0000000-0000-4000-8000-000000000001", Name: "Jay Chou", DisplayName: "周杰伦"}
	encoded, _ := json.Marshal([]ArtistRef{ref})
	got, err := decodeArtistRefs(encoded)
	want := ref
	want.Name = ref.DisplayName
	if err != nil || len(got) != 1 || got[0] != want {
		t.Fatalf("引用文字和主名都应为默认名称：%+v，错误 %v", got, err)
	}
	var fields []map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil || len(fields[0]) != 3 {
		t.Fatalf("ArtistRef 必须恰好三个字段: %s", encoded)
	}
	withRole := strings.Replace(string(encoded), `"name":"Jay Chou"`, `"name":"Jay Chou","role":"track_artist"`, 1)
	if _, err := decodeArtistRefs([]byte(withRole)); err == nil {
		t.Fatal("role 不属于 ArtistRef 合同")
	}
	empty, err := decodeArtistRefs([]byte("[]"))
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("空数组不能变 null: %+v %v", empty, err)
	}
	for name, mutate := range map[string]func(*ArtistRef){
		"id":      func(r *ArtistRef) { r.ArtistID = "wrong" },
		"name":    func(r *ArtistRef) { r.Name = " " },
		"display": func(r *ArtistRef) { r.DisplayName = "" }, "control": func(r *ArtistRef) { r.Name = "A\nB" },
		"oversize": func(r *ArtistRef) { r.Name = strings.Repeat("a", 4097) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := ref
			mutate(&bad)
			data, _ := json.Marshal([]ArtistRef{bad})
			if _, err := decodeArtistRefs(data); err == nil {
				t.Fatal("坏引用应拒绝")
			}
		})
	}
	for _, data := range []string{"", "null", "{}", "[null]", "[{}]", "[] []", string(encoded[:len(encoded)-1]), "[\xff]"} {
		if _, err := decodeArtistRefs([]byte(data)); err == nil {
			t.Fatalf("坏 JSON 通过: %q", data)
		}
	}
	repeated, _ := json.Marshal([]ArtistRef{ref, ref})
	if _, err := decodeArtistRefs(repeated); err == nil {
		t.Fatal("重复引用未拒绝")
	}
	tooMany := make([]ArtistRef, maxArtistRefs+1)
	for i := range tooMany {
		tooMany[i] = ref
	}
	data, _ := json.Marshal(tooMany)
	if _, err := decodeArtistRefs(data); err == nil {
		t.Fatal("超量引用未拒绝")
	}
}

func TestArtistDisplayCreditsAndConnectors(t *testing.T) {
	const first = "a0000000-0000-4000-8000-000000000001"
	const second = "a0000000-0000-4000-8000-000000000002"
	credits := []ArtistRef{
		{ArtistID: first, Name: "A", DisplayName: "甲"},
		{ArtistID: first, Name: "A Live", DisplayName: "甲"},
		{ArtistID: second, Name: "B", DisplayName: "乙"},
	}
	for _, tc := range []struct {
		name, raw, want string
		release         bool
	}{
		{"发行按身份去重", "A / A Live / B", "甲 / 乙", true},
		{"曲目保留连接词", "A & A Live feat. B", "甲 & 甲 feat. 乙", false},
		{"曲目缺少写法时连接默认名称", "A feat. C", "甲 / 乙", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(credits)
			if err != nil {
				t.Fatal(err)
			}
			decode := decodeTrackArtistRefs
			if tc.release {
				decode = decodeArtistRefsForDisplay
			}
			text := tc.raw
			refs, err := decode(data, &text)
			if err != nil || text != tc.want || len(refs) != 2 || refs[0].ArtistID != first || refs[0].Name != "甲" || refs[1].ArtistID != second || refs[1].Name != "乙" {
				t.Fatalf("%q 显示为 %q，预期 %q，引用 %+v，错误 %v", tc.raw, text, tc.want, refs, err)
			}
		})
	}
}

func TestDecodeArtistRefsForDisplayKeepsUnlinkedText(t *testing.T) {
	artist := "Various Artists"
	refs, err := decodeArtistRefsForDisplay([]byte("[]"), &artist)
	if err != nil || len(refs) != 0 || artist != "Various Artists" {
		t.Fatalf("无链接时应保留原文：%q，链接 %+v，错误 %v", artist, refs, err)
	}
}
