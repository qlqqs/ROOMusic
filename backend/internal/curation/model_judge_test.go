package curation

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJudgeVersionJSON(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		want    JudgeVersion
		wantErr string
	}{
		{name: "四位数字", version: `{"year":2018}`, want: JudgeVersion{Year: "2018"}},
		{name: "数字字符串", version: `{"year":"2018"}`, want: JudgeVersion{Year: "2018"}},
		{name: "布尔值", version: `{"year":true}`, wantErr: "cannot unmarshal bool"},
		{name: "五位数字", version: `{"year":20180}`, wantErr: "cannot unmarshal number"},
		{name: "原有字符串", version: `{"year":"abc"}`, want: JudgeVersion{Year: "abc"}},
		{name: "未知字段", version: `{"year":2018,"label":"合成厂牌"}`, wantErr: `unknown field "label"`},
		{
			name:    "省略年份",
			version: `{"country":"JP","edition":"合成再版","medium":"CD"}`,
			want:    JudgeVersion{Country: "JP", Edition: "合成再版", Medium: "CD"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var group JudgeGroup
			err := json.Unmarshal([]byte(`{"version":`+tc.version+`}`), &group)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("解码 %s 得到错误 %v，期望含 %q", tc.version, err, tc.wantErr)
				}
				return
			}
			if err != nil || group.Version != tc.want {
				t.Fatalf("解码 %s 得到 %+v，错误 %v，期望 %+v", tc.version, group.Version, err, tc.want)
			}
		})
	}
}

func TestJudgeHintLimits(t *testing.T) {
	const id = "10000000-0000-4000-8000-000000000001"
	makeCode := func(kind, value string) JudgeGroup {
		var g JudgeGroup
		g.Identifier.Kind, g.Identifier.Value = kind, value
		return g
	}
	release := makeCode("release", id)
	group := makeCode("release_group", id)
	barcode := makeCode("barcode", "4006381333931")
	name := JudgeGroup{Name: JudgeName{Release: "合成发行"}}
	for _, tc := range []struct {
		name, selected string
		groups         []JudgeGroup
		valid          bool
	}{
		{"五组和三个编号", "", []JudgeGroup{release, group, barcode, name, name}, true},
		{"第六组", "", []JudgeGroup{release, group, barcode, name, name, name}, false},
		{"所选候选算作一个编号", id, []JudgeGroup{release, group, name}, true},
		{"所选候选使编号超限", id, []JudgeGroup{release, group, barcode}, false},
		{"艺人编号使编号超限", "", []JudgeGroup{release, group, barcode, {ArtistID: id}}, false},
		{"发行编号格式错误", "", []JudgeGroup{makeCode("release", "不合法")}, false},
		{"发行组编号全零", "", []JudgeGroup{makeCode("release_group", "00000000-0000-0000-0000-000000000000")}, false},
		{"条码含字母", "", []JudgeGroup{makeCode("barcode", "40063813339AB")}, false},
		{"目录号含换行", "", []JudgeGroup{makeCode("catalog_number", "CAT\n85")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer := JudgeAnswer{Groups: tc.groups, SelectedID: tc.selected}
			if got := answer.ValidHints(); got != tc.valid {
				t.Fatalf("线索校验=%t，期望 %t：%+v", got, tc.valid, answer)
			}
		})
	}
}
