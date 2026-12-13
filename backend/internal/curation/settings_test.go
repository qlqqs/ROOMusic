package curation

import "testing"

func TestEffectiveRequestBudget(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		setting, window, reply int64
		want                   int64
		capped                 bool
	}{
		{"默认回复预留", 272000, 32768, 0, 28672, true},
		{"未知窗口", 272000, 0, 4096, 272000, false},
		{"设置更低", 16000, 32768, 0, 16000, false},
		{"相等", 28672, 32768, 0, 28672, false},
		{"显式回复上限", 272000, 32768, 2048, 30720, true},
		{"零剩余", 272000, 32768, 32768, 0, true},
		{"回复超过窗口", 272000, 32768, 65536, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if budget, capped := EffectiveRequestBudget(tc.setting, tc.window, tc.reply); budget != tc.want || capped != tc.capped {
				t.Errorf("实际上限 %d，封顶 %t，期望 %d、%t", budget, capped, tc.want, tc.capped)
			}
		})
	}
}
