package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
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
		reply, err := launcher.CorrectionText(ctx, f.admin.id, "", 2_000_000, 0, nil, items)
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
	got := runBlankBatch(t, "supported", blankBatch(8, 650))
	if got.Code != "request_budget" || len(got.Rows) != 0 || got.Input != 0 || got.Output != 0 {
		t.Fatalf("超限首轮结果 %+v", got)
	}
}

func previousBlankValue(key curation.FillSlot, file string) []curation.FillCheck {
	return []curation.FillCheck{{FillField: curation.FillField{Target: key.Target, Field: key.Field, Value: "旧值",
		Source: curation.FillCitation{File: file, Tag: "COMMENT", Quote: "旧值"}}, Accepted: true}}
}

func TestPostgreSQLFillBlankFollowupBudget(t *testing.T) {
	// 首轮文件格复用定义；三个逐文件决定使补答超过属性上限。
	items := blankBatch(1, 1700)
	item := &items[0]
	item.Previous = map[curation.FillSlot][]curation.FillCheck{}
	for _, f := range item.Releases[0].Files {
		for _, field := range []string{"title", "artist", "isrc"} {
			key := curation.FillSlot{Target: f.ID, Field: field}
			item.Previous[key] = previousBlankValue(key, f.ID)
		}
	}
	input := newFillRow(*item, 1).modelInput
	shape := fillBatchSchema([]fillModelInput{input}).size()
	if shape.exceedsLimits() || len(item.Previous) <= 5000 {
		t.Fatalf("夹具未跨越后续消息属性上限：首轮 %+v，冲突 %d", shape, len(item.Previous))
	}
	got := runBlankBatch(t, "supported", items, func(q schedulerRequest) {
		row := fillTestRow(input)
		album := row["r1"].(fillTestObject)
		for key, file := range map[string]string{"label": "f1", "edition": "f1701"} {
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
	answerRepair := func(q schedulerRequest, id string) {
		var wire struct {
			Tools []struct {
				Function struct{ Parameters json.RawMessage }
			}
		}
		requireCurationOK(t, json.Unmarshal(q.wire, &wire))
		row := corrections(true)[id].(fillTestObject)
		album := row["r1"].(fillTestObject)
		answer := fillTestObject{"items": fillTestObject{id: fillTestObject{"digest": row["digest"], "r1": fillTestObject{"edition": album["edition"]}}}}
		if len(wire.Tools) != 1 {
			t.Fatal("缺少补答工具")
		}
		requireCurationOK(t, validateFillSchema(wire.Tools[0].Function.Parameters, answerJSON(t, answer)))
		q.tool(t, "submit_corrections", answer)
	}
	got := runBlankBatch(t, "supported", items, func(q schedulerRequest) {
		q.tool(t, "submit_corrections", fillTestObject{"items": corrections(false)})
	}, func(q schedulerRequest) {
		answerRepair(q, "i1")
	}, func(q schedulerRequest) {
		q.tool(t, "submit_corrections", fillTestObject{"decisions": fillTestObject{"c1": "scan"}})
	}, func(q schedulerRequest) {
		answerRepair(q, "i3")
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

func TestPostgreSQLFillBlankRepairOnlyFailedScope(t *testing.T) {
	const toolName, callID, failedID = "submit_corrections", "call_synthetic_first", "i5"
	const failedIndex = 4
	for _, tc := range []struct{ name, support string }{{"工具", "supported"}, {"文本", "unsupported"}} {
		t.Run(tc.name, func(t *testing.T) {
			items := blankBatch(8, 1)
			firstRows := fillTestObject{}
			for i, item := range items {
				file := &item.Releases[0].Files[0]
				file.Path = fmt.Sprintf("合成目录/范围-%02d.flac", i+1)
				quote := fmt.Sprintf("合成版次-%02d", i+1)
				file.Tags["COMMENT"] = []string{quote}
				source := "f1"
				if i == failedIndex {
					source = "f99"
				}
				input := newFillRow(item, i+1).modelInput
				firstRows[input.ID] = fillTestRow(input, curation.FillField{Target: "r1", Field: "edition", Value: quote,
					Source: curation.FillCitation{File: source, Tag: "COMMENT", Quote: quote}})
			}
			isTool := tc.support == "supported"
			sendText := func(q schedulerRequest, answer json.RawMessage) {
				q.reply <- q.frame(t, map[string]string{"content": string(answer)}, "stop")
			}
			var firstInputs []json.RawMessage
			got := runBlankBatch(t, tc.support, items, func(q schedulerRequest) {
				var content string
				requireCurationOK(t, json.Unmarshal(q.Messages[len(q.Messages)-1].Content, &content))
				requireCurationOK(t, json.Unmarshal([]byte(content), &firstInputs))
				if len(firstInputs) != len(items) {
					t.Fatalf("首轮收到 %d 个范围，期望 %d", len(firstInputs), len(items))
				}
				answer := answerJSON(t, fillTestObject{"items": firstRows})
				if isTool {
					if len(q.Tools) != 1 || q.Tools[0].Function.Name != toolName {
						t.Fatalf("首轮缺少修正工具：%s", q.wire)
					}
					call := fillTestObject{"index": 0, "id": callID, "type": "function", "function": fillTestObject{"name": toolName, "arguments": string(answer)}}
					q.reply <- q.frame(t, fillTestObject{"tool_calls": []any{call}}, "tool_calls")
					return
				}
				if len(q.Tools) != 0 {
					t.Fatalf("文本首轮附带了工具：%s", q.wire)
				}
				sendText(q, answer)
			}, func(q schedulerRequest) {
				var wire struct {
					Tools []struct {
						Function struct{ Parameters json.RawMessage }
					}
					Messages []struct {
						Role, Content string
						ToolCallID    string `json:"tool_call_id"`
						ToolCalls     []struct {
							ID       string
							Function struct{ Name, Arguments string }
						} `json:"tool_calls"`
					}
				}
				requireCurationOK(t, json.Unmarshal(q.wire, &wire))
				wantMessages := 4
				if isTool {
					wantMessages = 5
				}
				if len(wire.Messages) != wantMessages {
					t.Fatalf("补答消息数量 %d，期望 %d：%s", len(wire.Messages), wantMessages, q.wire)
				}
				system, input, prior := wire.Messages[0], wire.Messages[1], wire.Messages[2]
				feedback := wire.Messages[wantMessages-1]
				if system.Role != "system" || input.Role != "user" || prior.Role != "assistant" || feedback.Role != "user" {
					t.Fatalf("补答消息角色或顺序不符：%s", q.wire)
				}
				wantInput := "[" + string(firstInputs[failedIndex]) + "]"
				if input.Content != wantInput {
					t.Errorf("补答应仅含失败项的首轮输入 %s，实际 %s", wantInput, input.Content)
				}
				priorAnswer := prior.Content
				if isTool {
					result := wire.Messages[3]
					if len(prior.ToolCalls) != 1 || prior.ToolCalls[0].ID != callID || prior.ToolCalls[0].Function.Name != toolName ||
						result.Role != "tool" || result.ToolCallID != callID || prior.Content != "" {
						t.Fatalf("补答应重放该项首轮工具调用及对应结果：%s", q.wire)
					}
					priorAnswer = prior.ToolCalls[0].Function.Arguments
				} else if len(prior.ToolCalls) != 0 || len(wire.Tools) != 0 {
					t.Fatalf("文本补答附带了工具：%s", q.wire)
				}
				wantPrior := answerJSON(t, fillTestObject{"items": fillTestObject{failedID: firstRows[failedID]}})
				if priorAnswer != string(wantPrior) {
					t.Errorf("补答应仅重放失败项的首轮答复 %s，实际 %s", wantPrior, priorAnswer)
				}
				if !strings.Contains(feedback.Content, "i5 r1.edition") || !strings.Contains(feedback.Content, "unknown_source_file") ||
					!strings.Contains(feedback.Content, "合成版次-05") {
					t.Errorf("补答缺少失败格的核对反馈：%s", feedback.Content)
				}
				for i, item := range items {
					if i == failedIndex {
						continue
					}
					for _, marker := range []string{fmt.Sprintf("i%d ", i+1), item.Digest, fmt.Sprintf("合成版次-%02d", i+1), fmt.Sprintf("范围-%02d.flac", i+1)} {
						if strings.Contains(feedback.Content, marker) {
							t.Errorf("反馈包含其他范围的内容 %q：%s", marker, feedback.Content)
						}
					}
				}
				answer := answerJSON(t, fillTestObject{"items": fillTestObject{failedID: fillTestObject{
					"digest": items[failedIndex].Digest, "r1": fillTestObject{"edition": fillTestObject{
						"value": "合成版次-05", "source": blankSource("tag", "f1", "COMMENT", "", 0, "合成版次-05"),
					}},
				}}})
				if isTool {
					if len(wire.Tools) != 1 {
						t.Fatalf("补答应收到一个工具：%s", q.wire)
					}
					requireCurationOK(t, validateFillSchema(wire.Tools[0].Function.Parameters, answer))
					q.tool(t, toolName, answer)
				} else {
					sendText(q, answer)
				}
			})
			if len(got.Rows) != len(items) || got.Code != "" {
				t.Fatalf("应完成八个范围：%+v", got)
			}
			for i, row := range got.Rows {
				if row.Error != "" || len(row.Checks) != 1 || !row.Checks[0].Accepted || row.Checks[0].Repaired != (i == failedIndex) {
					t.Errorf("i%d 的核对结果不符：%+v", i+1, row)
				}
			}
		})
	}
}
