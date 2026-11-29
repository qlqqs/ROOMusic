package runtime

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestProjectItemFromPreviewSnapshot(t *testing.T) {
	t.Run("动作预览", func(t *testing.T) {
		item := PlanItem{
			Input: json.RawMessage(`{"basis":"封套记载了现场录音"}`),
		}
		snapshot := []byte(`{
			"label":"修正专辑资料","icon":"edit","target":"潮线以北","changes":[],
			"params":[{"label":"标题","value":"潮线以南"}],"statement":"封套记载了现场录音"
		}`)
		if err := json.Unmarshal(snapshot, &item.Preview); err != nil {
			t.Fatal(err)
		}
		projectItem(&item)
		if item.Label != "修正专辑资料" || item.Icon != "edit" || item.Target != "潮线以北" ||
			item.Statement != "封套记载了现场录音" || item.Basis != nil || len(item.Changes) != 0 {
			t.Errorf("动作预览投影不符：%+v", item)
		}
		wantParams := []tool.Param{{Label: "标题", Value: "潮线以南"}}
		if !slices.Equal(item.Params, wantParams) {
			t.Errorf("参数 = %+v，期望 %+v", item.Params, wantParams)
		}
	})

	t.Run("旧预览", func(t *testing.T) {
		item := PlanItem{
			Input: json.RawMessage(`{"basis":{"source":"local","note":"封套原文"}}`),
		}
		snapshot := []byte(`{
			"label":"修正标题","target":"潮线以北",
			"changes":[{"field":"标题","before":"潮线以北","after":"潮线以南"}]
		}`)
		if err := json.Unmarshal(snapshot, &item.Preview); err != nil {
			t.Fatal(err)
		}
		projectItem(&item)
		if item.Label != "修正标题" || item.Target != "潮线以北" {
			t.Errorf("旧预览的标签与对象投影不符：%+v", item)
		}
		wantChanges := []tool.Change{{Field: "标题", Before: "潮线以北", After: "潮线以南"}}
		if !reflect.DeepEqual(item.Changes, wantChanges) {
			t.Errorf("字段改动 = %+v，期望 %+v", item.Changes, wantChanges)
		}
		wantBasis := tool.Basis{Source: "local", Note: "封套原文"}
		if item.Basis == nil || *item.Basis != wantBasis {
			t.Errorf("依据 = %+v，期望 %+v", item.Basis, wantBasis)
		}
		if item.Icon != "" || len(item.Params) != 0 || item.Statement != "" {
			t.Errorf("旧快照的动作展示字段应为空：%+v", item)
		}
	})
}
