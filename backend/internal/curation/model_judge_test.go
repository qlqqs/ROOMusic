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
