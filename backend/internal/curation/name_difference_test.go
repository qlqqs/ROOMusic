package curation

import (
	"encoding/json"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

func TestJudgeNearbyNameClassifications(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, album, externalAlbum, track, externalTrack string
		want                                             bool
	}{
		{"等价", "夜曲．鋼琴篇", "夜曲 钢琴篇", "ＣＡＦÉ!", "cafe", false},
		{"跨文字", "星の窓", "Hoshi no Mado", "夜の街", "Yoru no Machi", false},
		{"只多后缀", "夜幕边缘", "夜幕边缘 (Remastered 2009)", "晚风", "晚风 feat. 合成艺人", false},
		{"少量错字", "枝行谱", "枝航谱", "暮色之弦", "暮色之舷", true},
		{"相差很多", "东京深蓝夜曲", "晚风拂过长河", "微光照亮山谷", "列车掠过荒野", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, v := range [][2]string{{tc.album, tc.externalAlbum}, {tc.track, tc.externalTrack}} {
				for _, pair := range [][2]string{v, {v[1], v[0]}} {
					if got := nearbyName(pair[0], pair[1]); got != tc.want {
						t.Errorf("%q 与 %q 是否送模型=%t，期望 %t", pair[0], pair[1], got, tc.want)
					}
				}
			}
		})
	}
}

// 只有符号的艺人名也要取得到比对键，否则“不是同一人”的答复存不下来。
func TestSymbolNamesHaveComparisonKey(t *testing.T) {
	if err := textnorm.LoadEmbedded(); err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, name := range []string{"!!!", "†††", "★", "☆", "乐队"} {
		key := normalizedName(name)
		if key == "" || seen[key] != "" {
			t.Errorf("%q 的比对键 %q 为空或与 %q 相同", name, key, seen[key])
		}
		seen[key] = name
	}
}

// 已保存的 MusicBrainz 厂牌是占位写法时，界面当作没有厂牌。
func TestSnapshotPlaceholderLabelHidden(t *testing.T) {
	for name, want := range map[string]string{"[no label]": "", "[none]": "", "None": "", "N/A": "", "合成唱片": "合成唱片"} {
		var s musicBrainzMatchSnapshot
		if err := json.Unmarshal([]byte(`{"label-info":[{"label":{"name":"`+name+`"}}]}`), &s); err != nil {
			t.Fatal(err)
		}
		if got := s.label(); got != want {
			t.Errorf("厂牌 %q 显示为 %q，期望 %q", name, got, want)
		}
	}
}
