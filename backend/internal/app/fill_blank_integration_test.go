package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// 从修正入口发起请求，按顺序应答并在调用返回后核对上游实际收到的请求数。
func runBlankBatch(t *testing.T, support string, items []curation.FillItem, replies ...func(schedulerRequest)) model.CorrectionReply {
	t.Helper()
	f := newSchedulerFixture(t, WithCurationModel(false, model.Options{}))
	f.configure(t, &f.admin)
	f.update(t, http.MethodPut, stewardBase+"/settings", map[string]any{"overrides": map[string]string{"tool_support": support}})
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	type outcome struct {
		reply model.CorrectionReply
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		launcher := backgroundLauncher{api: f.application.app.trial.api}
		reply, err := launcher.CorrectionText(ctx, f.admin.id, "", 2_000_000, -1, items)
		done <- outcome{reply, err}
	}()
	for i := 0; ; i++ {
		select {
		case q := <-f.requests:
			if i >= len(replies) {
				t.Fatalf("收到第 %d 次上游调用，期望共 %d 次", i+1, len(replies))
			}
			replies[i](q)
		case got := <-done:
			if got.err != nil || got.reply.Failure != nil || i != len(replies) {
				t.Fatalf("收到 %d/%d 次调用，错误 %v，批次码 %q，模型错误 %+v", i, len(replies), got.err, got.reply.Code, got.reply.Failure)
			}
			requireCurationRuleRequestCount(t, f, int32(len(replies)))
			return got.reply
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

func TestPostgreSQLFillBlankFirstBudget(t *testing.T) {
	got := runBlankBatch(t, "supported", blankBatch(8, 35))
	if got.Code != "request_budget" || len(got.Rows) != 0 || got.Input != 0 || got.Output != 0 {
		t.Fatalf("超限首轮结果 %+v", got)
	}
}

func previousBlankValue(key curation.FillSlot, file string) []curation.FillCheck {
	return []curation.FillCheck{{FillField: curation.FillField{Target: key.Target, Field: key.Field, Value: "旧值",
		Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: "旧值"}}, Accepted: true}}
}

func TestPostgreSQLFillBlankFollowupBudget(t *testing.T) {
	// 单项首轮符合上限。整项修复加上每个文件一个标题冲突后，后续 Schema 超过 5000 个属性。
	items := blankBatch(1, 147)
	item := &items[0]
	item.Previous = map[curation.FillSlot][]curation.FillCheck{}
	for _, f := range item.Releases[0].Files {
		key := curation.FillSlot{Target: f.ID, Field: "title"}
		item.Previous[key] = previousBlankValue(key, f.ID)
	}
	input := newFillRow(*item, 1).modelInput
	shape := fillBatchSchema([]fillModelInput{input}).size()
	if shape.exceedsLimits() || shape.properties+len(item.Previous)+1 <= 5000 {
		t.Fatalf("夹具未跨越后续消息属性上限：首轮 %+v，冲突 %d", shape, len(item.Previous))
	}
	got := runBlankBatch(t, "supported", items, func(q schedulerRequest) {
		row := fillTestRow(input)
		album := row["r1"].(fillTestObject)
		for key, file := range map[string]string{"label": "f1", "edition": "f999"} {
			album[key] = fillTestObject{"value": "初版", "source": blankSource("tag", file, "COMMENT", "", 0, "初版")}
		}
		q.tool(t, "submit_corrections", fillTestObject{"items": fillTestObject{"i1": row}})
	})
	if got.Code != "" || len(got.Rows) != 1 || got.Input != 13 || got.Output != 7 {
		t.Fatalf("期望仅首轮用量，批次码 %q，项数 %d，用量 %d/%d", got.Code, len(got.Rows), got.Input, got.Output)
	}
	row := got.Rows[0]
	if row.Error != "" || row.Reconcile.Defaulted != len(item.Previous) || len(row.Checks) != 2 {
		t.Fatalf("项错误 %q，冲突计数 %+v，首轮检查 %+v", row.Error, row.Reconcile, row.Checks)
	}
	for slot := range item.Previous {
		if row.Slots[slot] != "keep" {
			t.Fatalf("冲突 %+v 的处置为 %q", slot, row.Slots[slot])
		}
	}
	byField := map[string]curation.FillCheck{}
	for _, c := range row.Checks {
		byField[c.Field] = c
		if c.Repaired || c.Value != "初版" || row.Slots[item.Slot(c.FillField)] != "new" {
			t.Fatalf("首轮值或处置改变：%+v", c)
		}
	}
	if !byField["label"].Accepted || byField["edition"].Accepted || byField["edition"].Reason != "unknown_source_file" {
		t.Fatalf("首轮核对结果改变：%+v", byField)
	}
}

func TestPostgreSQLFillBlankTextRows(t *testing.T) {
	items := blankBatch(4, 2)
	got := runBlankBatch(t, "unsupported", items, func(q schedulerRequest) {
		if len(q.Tools) != 0 {
			t.Fatal("文本测试收到了工具请求")
		}
		first := fillTestRow(newFillRow(items[0], 1).modelInput)
		delete(first["r1"].(fillTestObject), "year")
		delete(first["f1"].(fillTestObject), "role_credits")
		delete(first, "f2")
		bad := fillTestRow(newFillRow(items[3], 4).modelInput)
		bad["f1"].(fillTestObject)["bonus"] = "无"
		duplicate := answerJSON(t, fillTestRow(newFillRow(items[2], 3).modelInput))
		text := fmt.Sprintf(`{"items":{"i1":%s,"i3":%s,"i3":%s,"i4":%s}}`, answerJSON(t, first), duplicate, duplicate, answerJSON(t, bad))
		q.reply <- q.frame(t, map[string]string{"content": text}, "stop")
	})
	if got.Code != "" || len(got.Rows) != 4 {
		t.Fatalf("文本批次码 %q，项数 %d", got.Code, len(got.Rows))
	}
	for i, want := range []string{"", "missing_row", "duplicate_row", "invalid_row"} {
		if got.Rows[i].Error != want {
			t.Errorf("i%d 错误 %q，期望 %q", i+1, got.Rows[i].Error, want)
		}
	}
	row := got.Rows[0]
	// 发行年份、一格角色，以及整个文件（三个普通格加一格角色）。
	if row.Reconcile.MissingCells != 6 || len(row.Checks) != 0 || got.Rows[1].Reconcile.MissingCells != 0 {
		t.Fatalf("缺格计数 %d，缺项计数 %d，首项检查 %+v", row.Reconcile.MissingCells, got.Rows[1].Reconcile.MissingCells, row.Checks)
	}
	curation.WalkFillSlots(items[0].Releases, func(slot curation.FillSlot, _ int) {
		if row.Slots[slot] != "none" {
			t.Errorf("缺格或占位 %+v 的处置为 %q", slot, row.Slots[slot])
		}
	})
}

func TestPostgreSQLFillBlankMultiRepair(t *testing.T) {
	items := blankBatch(3, 1)
	clean := items[1].Releases[0]
	conflict := curation.FillSlot{Target: clean.ID, Field: "label"}
	items[1].Previous = map[curation.FillSlot][]curation.FillCheck{conflict: previousBlankValue(conflict, clean.Files[0].ID)}
	corrections := func(repair bool) fillTestObject {
		batch := fillTestObject{}
		for i, item := range items {
			m := newFillRow(item, i+1).modelInput
			row := fillTestRow(m)
			if i == 1 && repair {
				continue
			}
			if i != 1 {
				file := "f99"
				if repair {
					file = "f1"
				}
				row["r1"].(fillTestObject)["edition"] = fillTestObject{"value": "初版", "source": blankSource("tag", file, "COMMENT", "", 0, "初版")}
			}
			batch[m.ID] = row
		}
		return batch
	}
	got := runBlankBatch(t, "supported", items, func(q schedulerRequest) {
		q.tool(t, "submit_corrections", fillTestObject{"items": corrections(false)})
	}, func(q schedulerRequest) {
		var wire struct {
			Tools []struct {
				Function struct{ Parameters json.RawMessage }
			}
		}
		if err := json.Unmarshal(q.wire, &wire); err != nil || len(wire.Tools) != 1 {
			t.Fatalf("后续工具数量 %d，解码错误 %v", len(wire.Tools), err)
		}
		schema := wire.Tools[0].Function.Parameters
		batch := corrections(true)
		answer := fillTestObject{"items": batch, "decisions": fillTestObject{"c1": "scan"}}
		validate := func() error { return tool.ValidateInput(schema, answerJSON(t, answer)) }
		if err := validate(); err != nil {
			t.Fatalf("合并的修复和决定未通过上游 Schema：%v", err)
		}
		for _, id := range []string{"i1", "i3"} {
			row := batch[id]
			delete(batch, id)
			if validate() == nil {
				t.Errorf("后续 Schema 允许省略待修项 %s", id)
			}
			batch[id] = row
		}
		batch["i2"] = fillTestRow(newFillRow(items[1], 2).modelInput)
		if validate() == nil {
			t.Error("后续 Schema 接受了无需修复的 i2")
		}
		delete(batch, "i2")
		q.tool(t, "submit_corrections", answer)
	})
	if got.Code != "" || len(got.Rows) != 3 {
		t.Fatalf("修复批次码 %q，项数 %d", got.Code, len(got.Rows))
	}
	for _, i := range []int{0, 2} {
		row := got.Rows[i]
		if row.Error != "" || len(row.Checks) != 1 || !row.Checks[0].Accepted || !row.Checks[0].Repaired ||
			row.Checks[0].Target != items[i].Releases[0].ID || row.Checks[0].Field != "edition" {
			t.Errorf("i%d 未按项修复：%+v", i+1, row)
		}
	}
	if row := got.Rows[1]; row.Error != "" || row.Slots[conflict] != "scan" || row.Reconcile.Reverted != 1 {
		t.Fatalf("冲突项处置 %+v", row)
	}
}
