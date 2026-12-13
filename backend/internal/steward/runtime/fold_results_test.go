package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestFoldReadResultsPreservesEvidenceAndCurrentTools(t *testing.T) {
	body := `{"items":[{"title":"合成甲","release_id":"edition","snapshot_id":"snapshot","source":"musicbrainz","candidates":[{"external_id":"candidate","title":"` + strings.Repeat("!", 5000) + `"}]}],"pagination":{"page":1,"page_size":4,"total":4}}`
	makeResult := func(name, value string, cut bool) Message {
		input, err := messageInput(messageContent{Source: &toolSource{Name: name, Untrusted: true, Truncated: cut},
			Message: provider.Message{Role: provider.RoleTool, Content: []provider.ContentBlock{{Type: provider.BlockToolResult,
				ToolResult: &provider.ToolResult{CallID: "x", Content: value}}}}}, provider.Usage{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return Message{Role: "tool", Content: input.Content}
	}
	first := makeResult("api_list_conflicts", body, false)
	oldCut := makeResult("api_list_conflicts", strings.Repeat("!", 3000), true)
	write := makeResult("match_release_external", body, false)
	last := makeResult("get_release", body, false)
	history := []Message{first, oldCut, write, {Role: "assistant"}, last}
	folded, n := foldReadResults(history)
	if n != 2 || !bytes.Equal(folded[4].Content, last.Content) || !bytes.Equal(folded[2].Content, write.Content) ||
		!bytes.Equal(history[0].Content, first.Content) || !bytes.Equal(history[1].Content, oldCut.Content) {
		t.Fatal("仅可替换较早只读结果的出站副本")
	}
	for i, want := range []string{"snapshot", "original_truncated"} {
		var content messageContent
		if err := json.Unmarshal(folded[i].Content, &content); err != nil {
			t.Fatal(err)
		}
		block := content.Content[0].ToolResult
		if !content.Source.Untrusted || block.CallID != "x" || !strings.Contains(block.Content, want) ||
			!json.Valid([]byte(block.Content)) || strings.Contains(block.Content, "!!!") {
			t.Fatalf("缩短后的依据不正确 %s", block.Content)
		}
		if i == 0 && !strings.Contains(block.Content, `"external_id":"candidate"`) {
			t.Fatal("无法按旧索引里的候选编号继续取证")
		}
	}
}

func TestFoldedPageKeepsContinuationAndEvidenceStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		page string
		want string
	}{
		{"search_library", `"pagination":{"page":2,"page_size":20,"total":1000,"total_relation":"gte","has_more":true}`, `"total_relation":"gte","has_more":true`},
		{"get_music_metadata", `"metadata":{"mbid":"external"},"next_offset":25`, `"next_offset":25`},
		{"api_get_match_candidate", `"snapshot_id":"snap","external_id":"candidate","tracklist_status":"partial"`, `"tracklist_status":"partial"`},
	} {
		result := "{" + tc.page + `,"description":"` + strings.Repeat("!", 2500) + `"}`
		brief := briefReadResult(toolSource{Name: tc.name}, result)
		if !json.Valid([]byte(brief)) || !strings.Contains(brief, tc.want) {
			t.Fatalf("%s 收短时遗漏分页或快照字段 %s", tc.name, brief)
		}
	}
}

func TestLongInvestigationResumesChoiceAndReadsSelectedTrack(t *testing.T) {
	store := &c10SummaryStore{}
	registry := tool.NewRegistry()
	var reads atomic.Int64
	if err := registry.Register(AskUserTool()); err != nil {
		t.Fatal(err)
	}
	if err := registry.Register(tool.Definition{Name: "api_get_match_candidate", Scope: tool.ScopeRead, MinRole: tool.RoleAdmin, Untrusted: true,
		Input:  json.RawMessage(`{"type":"object","properties":{"snapshot_id":{"type":"string"},"external_id":{"type":"string"},"page":{"type":"integer"}},"required":["snapshot_id","external_id","page"]}`),
		Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(_ context.Context, _ tool.Caller, args json.RawMessage) (json.RawMessage, error) {
			reads.Add(1)
			var in struct {
				Snapshot string `json:"snapshot_id"`
				External string `json:"external_id"`
				Page     int    `json:"page"`
			}
			if err := json.Unmarshal(args, &in); err != nil {
				return nil, err
			}
			track := "合成第五轨"
			if in.Page == 1 {
				track = strings.Repeat("长曲表！", 1600)
			}
			return json.Marshal(map[string]any{"snapshot_id": in.Snapshot, "external_id": in.External, "items": []map[string]any{{"position": 5, "title": track}}})
		}}); err != nil {
		t.Fatal(err)
	}
	const conclusion = "四张发行均已逐张核查，暂缺确切的版本依据。"
	const decision = "严格区分版本"
	const question = "这批匹配采用哪一种版本标准？"
	mainCalls, foldedSeen := 0, false
	p := &fakeProvider{next: func(_ context.Context, _ int, req provider.Request) ([]provider.Event, error) {
		if req.System == SummarySystemPrompt {
			return []provider.Event{{Type: provider.EventText, Text: "核对四张合成发行的版本证据。"}, modelDone(provider.FinishNormal)}, nil
		}
		mainCalls++
		wire, err := json.Marshal(req.Messages)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(wire, []byte("reread")) {
			foldedSeen = true
		}
		switch {
		case mainCalls <= 13:
			var events []provider.Event
			for i := 0; i < 2; i++ {
				n := (mainCalls-1)*2 + i
				e := modelCall("api_get_match_candidate", fmt.Sprintf(`{"snapshot_id":"s%d","external_id":"e%d","page":1}`, n%4, n))
				e.ToolCall.ID = fmt.Sprintf("query-%d", n)
				events = append(events, e)
			}
			return append(events, modelDone(provider.FinishToolCalls)), nil
		case mainCalls == 14:
			return []provider.Event{{Type: provider.EventText, Text: conclusion}, modelCall(askUserName, `{"question":"`+question+`","options":[{"label":"`+decision+`"},{"label":"采用代表版"}]}`), modelDone(provider.FinishToolCalls)}, nil
		case mainCalls == 15:
			if !bytes.Contains(wire, []byte(conclusion)) || !bytes.Contains(wire, []byte(question)) || !bytes.Contains(wire, []byte("采用代表版")) || req.Messages[len(req.Messages)-1].Content[0].Text != decision {
				t.Fatal("点选后缺少原问题、选项、逐项结论或真实用户决定")
			}
			return []provider.Event{{Type: provider.EventText, Text: "四张均保留待处理。"}, modelDone(provider.FinishNormal)}, nil
		case mainCalls == 16:
			return []provider.Event{modelCall("api_get_match_candidate", `{"snapshot_id":"s0","external_id":"e0","page":2}`), modelDone(provider.FinishToolCalls)}, nil
		case mainCalls == 17:
			if !strings.Contains(req.Messages[len(req.Messages)-1].Content[0].ToolResult.Content, "合成第五轨") {
				t.Fatal("指定快照的曲目没有传给管家")
			}
			return []provider.Event{modelDone(provider.FinishNormal)}, nil
		default:
			t.Fatalf("多余的模型调用 %d", mainCalls)
			return nil, nil
		}
	}}
	params := runParams(p)
	params.Protocol = provider.ProtocolOpenAI
	params.ModelContextWindow = 160000
	params.Caller.User.Role = string(tool.RoleAdmin)
	for i, turn := range []struct {
		text string
		end  EndReason
	}{{"检查四张合成发行", EndAwaitingAnswer}, {decision, EndCompleted}, {"查第一版的第五轨", EndCompleted}} {
		params.Text = turn.text
		// 点选和追问重新创建运行器，验证仅靠落库消息即可接续。
		runner := NewRunner(store, registry, slog.New(slog.DiscardHandler))
		var end RunEnd
		if err := runner.Run(t.Context(), params, func(e Event) {
			if e.End != nil {
				end = *e.End
			}
		}); err != nil || end.Reason != turn.end {
			t.Fatalf("第 %d 轮结束原因 %+v，错误 %v", i+1, end, err)
		}
		if total := reads.Load(); i <= 1 && total != 26 {
			t.Fatalf("严格版本选择重复查询了证据，累计 %d 次", total)
		}
	}
	if total := reads.Load(); !foldedSeen || total != 27 || mainCalls != 17 {
		t.Fatalf("折叠=%v 读取=%d 模型请求=%d", foldedSeen, total, mainCalls)
	}
}
