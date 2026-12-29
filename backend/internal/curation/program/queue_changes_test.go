package program

import (
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
)

// 只有“上次条数加新增数等于现在条数”才算只是新增，投影过的编号不重复列出。
func TestAddedSuppressions(t *testing.T) {
	projected := map[string]bool{"甲": true, "乙": true}
	for _, tc := range []struct {
		name            string
		ids             []string
		total, previous int64
		added           []string
		mismatch        string
	}{
		{"第一次读到", []string{"丙", "丁"}, 2, 0, []string{"丙", "丁"}, ""},
		{"去掉投影过的", []string{"甲", "丙", "乙"}, 3, 2, []string{"丙"}, ""},
		{"回看范围外还有旧记录", []string{"乙", "丙"}, 9, 8, []string{"丙"}, ""},
		{"没有变化", []string{"甲", "乙"}, 2, 2, nil, ""},
		{"删了一条", []string{"甲"}, 1, 2, nil, "suppression_removed"},
		{"删一条加一条", []string{"甲", "丙"}, 2, 2, []string{"丙"}, "suppression_removed"},
		{"全部删除", nil, 0, 2, nil, "suppression_removed"},
		{"早于回看范围的写入", []string{"甲", "乙"}, 3, 2, nil, "suppression_unseen"},
		{"新增一条同时有一条早于回看范围", []string{"甲", "乙", "丙"}, 4, 2, []string{"丙"}, "suppression_unseen"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ids := slices.Clone(tc.ids)
			added, mismatch := addedSuppressions(curation.SuppressionWindow{IDs: ids, Total: tc.total}, tc.previous, projected)
			if !slices.Equal(added, tc.added) || mismatch != tc.mismatch {
				t.Errorf("新增 %v、原因 %q，期望 %v、%q", added, mismatch, tc.added, tc.mismatch)
			}
			// 投影后要把整个窗口记成已投影，去重不能改动它。
			if !slices.Equal(ids, tc.ids) {
				t.Errorf("窗口被改成 %v，原为 %v", ids, tc.ids)
			}
		})
	}
}
