package upstreammock

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCorrectionReplyBindsLocalIdentifiersAndSources(t *testing.T) {
	input := `[
	  {"item_id":"i3","digest":"alpha","releases":[{"release_id":"r7","files":[{"file_id":"f8","path":"A/otherwise.flac","tags":{"ALBUM":["  合成甲  "]}}]}]},
	  {"item_id":"i9","digest":"beta","releases":[{"release_id":"r7","files":[{"file_id":"f8","path":"合集/合成乙/01.flac"}]}]}
	]`
	request := turn{system: "你在整理本地音乐目录。", user: input}
	rep := (script{}).reply(request)
	if len(rep.Calls) != 0 {
		t.Fatalf("无工具修正返回工具：%+v", rep.Calls)
	}
	var result struct {
		Items []struct {
			ID     string `json:"item_id"`
			Digest string
			Fields []struct {
				Target, Value string
				Source        struct {
					File       string `json:"file_id"`
					Tag, Quote string
					Segment    *int
				}
			}
		}
	}
	if err := json.Unmarshal([]byte(rep.Text), &result); err != nil || len(result.Items) != 2 {
		t.Fatalf("文本 JSON %s：%v", rep.Text, err)
	}
	for i, expected := range []struct{ id, digest, value, quote string }{
		{"i3", "alpha", "合成甲", "  合成甲  "}, {"i9", "beta", "合成乙", "合成乙"},
	} {
		item := result.Items[i]
		if item.ID != expected.id || item.Digest != expected.digest || len(item.Fields) != 1 {
			t.Fatalf("第 %d 行缺少本项编号、摘要或字段：%+v", i, item)
		}
		field := item.Fields[0]
		if field.Target != "r7" || field.Source.File != "f8" || field.Value != expected.value || field.Source.Quote != expected.quote {
			t.Fatalf("第 %d 行出处串项：%+v", i, field)
		}
		if i == 0 && (field.Source.Tag != "ALBUM" || field.Source.Segment != nil) ||
			i == 1 && (field.Source.Segment == nil || *field.Source.Segment != 1 || field.Source.Tag != "") {
			t.Fatalf("第 %d 行引用位置错误：%+v", i, field.Source)
		}
	}
	for _, tc := range []struct {
		frames     stream
		usage, end string
	}{
		{responses(rep), "input_tokens", "response.completed"},
		{chat(rep), "prompt_tokens", "[DONE]"},
		{messages(rep), "input_tokens", "message_stop"},
	} {
		var wire strings.Builder
		for _, event := range tc.frames {
			wire.WriteString(event.data)
		}
		if !strings.Contains(wire.String(), tc.usage) || !strings.Contains(wire.String(), tc.end) || strings.Contains(wire.String(), "tool_calls") {
			t.Fatalf("修正流需要用量、结束标志和纯文本：%s", wire.String())
		}
	}
}
