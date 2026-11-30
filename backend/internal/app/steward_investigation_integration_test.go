package app

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestPostgreSQLStewardConflictInvestigationChoiceAndSnapshot(t *testing.T) {
	f := newCurationFixture(t)
	targets := seedConflictEvidence(t, f)
	chat := newStewardAPIFixture(t, f.application, f.admin)
	id := chat.conversation(t, "assistant")
	before := countRows(t, f.application, "SELECT count(*) FROM operations")
	read := func(index, disc, page, size int) stewardAPIStep {
		target := targets[index]
		return stewardAPIStep{"call_api", map[string]any{"tool": "api_get_match_candidate", "input": map[string]any{
			"id": target.ReleaseID, "source": target.Choice.Source, "snapshot_id": target.Choice.SnapshotID,
			"external_id": target.Choice.ExternalID, "disc": disc, "page": page, "page_size": size,
		}}}
	}
	steps := [][]stewardAPIStep{{{"call_api", map[string]any{"tool": "api_list_conflicts", "input": map[string]any{"state": "open", "page": 1, "page_size": 10}}}}}
	for i := 0; i < 25; i++ {
		query := read(i%len(targets), 1, (i/len(targets))%2+1, 1)
		if i%3 == 0 {
			steps = append(steps, []stewardAPIStep{query})
		} else {
			steps[len(steps)-1] = append(steps[len(steps)-1], query)
		}
	}
	const question = "已经核实四张发行的内容。按具体发行版本处理，还是采用代表版？"
	const answer = "严格区分版本"
	steps = append(steps, []stewardAPIStep{{"ask_user", map[string]any{"question": question, "options": []map[string]string{{"label": answer}, {"label": "采用代表版"}}}}})
	res := chat.askBatches(t, id, "核对四个合成发行", steps...)
	stewardAPIEvent(t, res, func(e runtime.Event) bool { return e.End != nil && e.End.Reason == runtime.EndAwaitingAnswer })
	detail := chat.detail(t, id)
	calls := 0
	listBytes := 0
	for _, m := range detail.Messages {
		for _, c := range m.ToolCalls {
			if c.Status != "succeeded" || c.Truncated {
				t.Fatalf("调查工具 %s 缺少完整结果，状态 %s", c.Name, c.Status)
			}
			calls++
			if c.Name == "api_list_conflicts" {
				var page struct {
					Items []struct{ Candidates []json.RawMessage }
				}
				if err := json.Unmarshal(c.Output, &page); err != nil {
					t.Fatal(err)
				}
				total := 0
				for _, item := range page.Items {
					total += len(item.Candidates)
				}
				if len(page.Items) != 4 || total != 68 {
					t.Fatalf("读到 %d 张发行、%d 个候选", len(page.Items), total)
				}
				listBytes = len(c.Output)
			}
		}
	}
	if calls != 27 || listBytes == 0 || listBytes >= 64<<10 {
		t.Fatalf("工具调用 %d 次，候选简表 %d 字节", calls, listBytes)
	}
	t.Logf("四张发行、68 个候选的管家列表 %d 字节；实际工具调用 %d 次", listBytes, calls)

	res = chat.askBatches(t, id, answer)
	stewardAPIEvent(t, res, func(e runtime.Event) bool { return e.End != nil && e.End.Reason == runtime.EndCompleted })
	requests := chat.modelRequests()
	var prompt stewardAPIModelRequest
	if err := json.Unmarshal(requests[len(requests)-1], &prompt); err != nil {
		t.Fatal(err)
	}
	hasQuestion := false
	for _, msg := range prompt.Messages {
		for _, c := range msg.Calls {
			if c.Function.Name == "ask_user" && bytes.Contains([]byte(c.Function.Arguments), []byte(question)) {
				hasQuestion = true
			}
		}
	}
	last := prompt.Messages[len(prompt.Messages)-1]
	if !hasQuestion || last.Role != "user" || string(last.Content) != `"`+answer+`"` || len(chat.detail(t, id).Plans) != 0 {
		t.Fatal("续答缺少原问题或选择，或意外产生了写入方案")
	}

	res = chat.askBatches(t, id, "核对第一张候选第二碟第二首", []stewardAPIStep{read(0, 2, 2, 1)})
	stewardAPIEvent(t, res, func(e runtime.Event) bool { return e.End != nil && e.End.Reason == runtime.EndCompleted })
	requests = chat.modelRequests()
	if !bytes.Contains(requests[len(requests)-1], []byte("样本 02-02")) || countRows(t, f.application, "SELECT count(*) FROM operations") != before {
		t.Fatal("曲目证据未能重读或只读调查产生了操作")
	}
}
