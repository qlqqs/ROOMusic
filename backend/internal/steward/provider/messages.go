package provider

import (
	"encoding/json"
	"sort"
	"strings"
)

type messagesWire struct {
	Role    Role  `json:"role"`
	Content []any `json:"content"`
}

func messagesRequest(request Request) (map[string]any, bool, error) {
	messages := make([]messagesWire, 0, len(request.Messages))
	for _, message := range request.Messages {
		if err := validateMessage(message); err != nil {
			return nil, false, err
		}
		role := message.Role
		if role == RoleTool {
			role = RoleUser
		}
		content := make([]any, 0, len(message.Content))
		blocks := message.Content
		if raw := protocolBlocks(message, ProtocolMessages); len(raw) > 0 {
			for _, block := range raw {
				content = append(content, block)
			}
			blocks = nil
		}
		for _, block := range blocks {
			var wire any
			switch block.Type {
			case BlockText:
				wire = map[string]any{"type": "text", "text": block.Text}
			case BlockImage:
				wire = imagePart(ProtocolMessages, *block.Image)
			case BlockToolCall:
				call := block.ToolCall
				args, err := normalizedArguments(string(call.Arguments))
				if err != nil {
					return nil, false, err
				}
				if len(args) == 0 || args[0] != '{' {
					return nil, false, failure(ErrorOther, 0, "Messages 工具参数必须是 JSON 对象", "")
				}
				wire = map[string]any{"type": "tool_use", "id": call.ID, "name": call.Name, "input": args}
			case BlockToolResult:
				result := block.ToolResult
				var content any = result.Content
				if len(result.Images) > 0 {
					parts := []any{textPart(ProtocolMessages, result.Content)}
					for _, img := range result.Images {
						parts = append(parts, imagePart(ProtocolMessages, img))
					}
					content = parts
				}
				wire = map[string]any{"type": "tool_result", "tool_use_id": result.CallID, "content": content, "is_error": result.IsError}
			case BlockOpaque:
				if block.Opaque.Protocol != ProtocolMessages {
					continue
				}
				content = append(content, block.Opaque.Data)
				continue
			}
			content = append(content, wire)
		}
		if len(content) == 0 {
			continue
		}
		// 连续的 tool/user 消息属于同一用户轮次，合并所有并行结果，
		// 再稳定地把 tool_result 移到文本之前；assistant 块的顺序不改变。
		if role == RoleUser && len(messages) > 0 && messages[len(messages)-1].Role == RoleUser {
			last := &messages[len(messages)-1]
			last.Content = append(last.Content, content...)
		} else {
			messages = append(messages, messagesWire{Role: role, Content: content})
		}
	}
	for i := range messages {
		if messages[i].Role != RoleUser {
			continue
		}
		var results, rest []any
		for _, block := range messages[i].Content {
			var kind string
			switch b := block.(type) {
			case map[string]any:
				kind, _ = b["type"].(string)
			case json.RawMessage:
				var header struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(b, &header) != nil {
					return nil, false, invalidMessage()
				}
				kind = header.Type
			}
			if kind == "tool_result" {
				results = append(results, block)
			} else {
				rest = append(rest, block)
			}
		}
		messages[i].Content = append(results, rest...)
	}
	body := map[string]any{"model": request.Model, "max_tokens": request.MaxOutputTokens, "stream": true, "messages": messages}
	if request.ReasoningEffort != "" {
		body["output_config"] = map[string]string{"effort": request.ReasoningEffort}
		if request.ForceTool == "" {
			body["thinking"] = map[string]string{"type": "adaptive"}
		}
	}
	if request.autoTool {
		body["tool_choice"] = map[string]string{"type": "auto"}
	}
	if request.System != "" {
		body["system"] = request.System
	}
	marked := false
	if !request.noCacheControl {
		control := map[string]string{"type": "ephemeral"}
		if request.System != "" && !request.SkipMessagesSystemCache {
			body["system"] = []map[string]any{{"type": "text", "text": request.System, "cache_control": control}}
			marked = true
		}
		// 只有带会话缓存键的请求会复用历史，一次性请求可省去消息缓存的写入费用。
		if request.PromptCacheKey != "" {
			marked = markMessagesCacheBlocks(messages, control) || marked
		}
	}
	tools := make([]any, 0, len(request.Tools)+1)
	for _, definition := range request.Tools {
		if len(definition.InputSchema) == 0 {
			definition.InputSchema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		wire := map[string]any{"name": definition.Name, "description": definition.Description, "input_schema": definition.InputSchema}
		if definition.Strict {
			wire["strict"] = true
		}
		tools = append(tools, wire)
	}
	if request.NativeSearch && request.ForceTool == "" {
		limit := 5
		if request.MaxNativeSearchCalls > 0 {
			limit = min(limit, request.MaxNativeSearchCalls)
		}
		tools = append(tools, map[string]any{"type": "web_search_20250305", "name": "web_search", "max_uses": limit})
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	if request.ForceTool != "" {
		body["tool_choice"] = map[string]any{"type": "tool", "name": request.ForceTool, "disable_parallel_tool_use": true}
	}
	return body, marked, nil
}

func markMessagesCacheBlocks(messages []messagesWire, control map[string]string) bool {
	if len(messages) == 0 {
		return false
	}
	last := len(messages) - 1
	marked := markLastLocalMessageBlock(messages[last].Content, control)
	if len(messages) < 4 {
		return marked
	}
	users := 0
	for i := last; i >= 0; i-- {
		if messages[i].Role != RoleUser {
			continue
		}
		users++
		if users == 2 && i != last {
			return markLastLocalMessageBlock(messages[i].Content, control) || marked
		}
	}
	return marked
}

func markLastLocalMessageBlock(blocks []any, control map[string]string) bool {
	for i := len(blocks) - 1; i >= 0; i-- {
		// 原样回传的块是 RawMessage，只有本地编码的 map 块可标记。
		if block, ok := blocks[i].(map[string]any); ok {
			block["cache_control"] = control
			return true
		}
	}
	return false
}

type messageBlock struct {
	kind                              string
	raw                               json.RawMessage
	fields                            map[string]json.RawMessage
	id, name                          string
	text                              strings.Builder
	citations                         []json.RawMessage
	arguments                         strings.Builder
	hasArguments                      bool
	thinking, signature               strings.Builder
	changedThinking, changedSignature bool
}

type messagesUsage struct {
	Input         *int64 `json:"input_tokens"`
	Output        *int64 `json:"output_tokens"`
	CacheCreation *int64 `json:"cache_creation_input_tokens"`
	CacheRead     *int64 `json:"cache_read_input_tokens"`
}

type messagesParser struct {
	rawBlocks           map[int]json.RawMessage
	searches            map[string]string
	incompleteArguments error
	blocks              map[int]*messageBlock
	usage               messagesUsage
	finish              string
}

func (p *messagesParser) parse(event *sseEvent) ([]Event, bool, error) {
	if event.name == "ping" {
		event.opening = true
		return nil, false, nil
	}
	var frame struct {
		Type         string          `json:"type"`
		Index        int             `json:"index"`
		ContentBlock json.RawMessage `json:"content_block"`
		Delta        struct {
			Type        string          `json:"type"`
			Text        string          `json:"text"`
			PartialJSON string          `json:"partial_json"`
			Thinking    string          `json:"thinking"`
			Signature   string          `json:"signature"`
			StopReason  *string         `json:"stop_reason"`
			Citation    json.RawMessage `json:"citation"`
		} `json:"delta"`
		Message struct {
			Usage *messagesUsage `json:"usage"`
		} `json:"message"`
		Usage *messagesUsage `json:"usage"`
	}
	if json.Unmarshal([]byte(event.data), &frame) != nil || frame.Type == "" {
		return nil, false, failure(ErrorInvalidResponse, 0, "无法解析 Messages 流事件", "")
	}
	if event.name != "" && event.name != frame.Type {
		return nil, false, failure(ErrorInvalidResponse, 0, "Messages 事件名与类型不一致", "")
	}
	switch frame.Type {
	case "ping":
		event.opening = true
		return nil, false, nil
	case "error":
		return nil, false, streamResponseFailure(0, []byte(event.data), "")
	case "message_start":
		event.opening = true
		return p.updateUsage(frame.Message.Usage), false, nil
	case "message_delta":
		if frame.Delta.StopReason != nil {
			p.finish = *frame.Delta.StopReason
		}
		return p.updateUsage(frame.Usage), false, nil
	case "message_stop":
		if len(p.blocks) != 0 {
			return nil, false, failure(ErrorInvalidResponse, 0, "Messages 在内容块完成前结束", "")
		}
		if p.incompleteArguments != nil && finishEvent(ProtocolMessages, p.finish).Finish.Reason != FinishOutputLimit {
			return nil, false, p.incompleteArguments
		}
		done := finishEvent(ProtocolMessages, p.finish)
		done.ProviderBlocks = orderedBlocks(ProtocolMessages, p.rawBlocks)
		return []Event{done}, true, nil
	case "content_block_start":
		return p.startBlock(frame.Index, frame.ContentBlock)
	case "content_block_delta":
		block := p.blocks[frame.Index]
		if block == nil {
			return nil, false, failure(ErrorInvalidResponse, 0, "Messages 增量缺少对应内容块", "")
		}
		switch frame.Delta.Type {
		case "text_delta":
			if block.kind != "text" {
				return nil, false, invalidDelta()
			}
			block.text.WriteString(frame.Delta.Text)
			return []Event{{Type: EventText, Text: frame.Delta.Text}}, false, nil
		case "input_json_delta":
			if block.kind != "tool_use" && block.kind != "server_tool_use" {
				return nil, false, invalidDelta()
			}
			block.hasArguments = true
			block.arguments.WriteString(frame.Delta.PartialJSON)
		case "citations_delta":
			if block.kind != "text" || !json.Valid(frame.Delta.Citation) {
				return nil, false, invalidDelta()
			}
			block.citations = append(block.citations, frame.Delta.Citation)
		case "thinking_delta":
			if block.kind != "thinking" {
				return nil, false, invalidDelta()
			}
			block.changedThinking = true
			block.thinking.WriteString(frame.Delta.Thinking)
		case "signature_delta":
			if block.kind != "thinking" {
				return nil, false, invalidDelta()
			}
			block.changedSignature = true
			block.signature.WriteString(frame.Delta.Signature)
		}
	case "content_block_stop":
		return p.stopBlock(frame.Index)
	}
	// 协议版本允许新增事件和 delta 类型；未核实的增量不解释。
	return nil, false, nil
}

func invalidDelta() *Error {
	return failure(ErrorInvalidResponse, 0, "Messages 增量与内容块类型不一致", "")
}

func (p *messagesParser) startBlock(index int, raw json.RawMessage) ([]Event, bool, error) {
	var initial struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		Name      string `json:"name"`
		Text      string `json:"text"`
		Thinking  string `json:"thinking"`
		Signature string `json:"signature"`
	}
	if index < 0 || p.blocks[index] != nil || json.Unmarshal(raw, &initial) != nil || initial.Type == "" {
		return nil, false, failure(ErrorInvalidResponse, 0, "Messages 内容块无效", "")
	}
	block := &messageBlock{kind: initial.Type, raw: raw, id: initial.ID, name: initial.Name}
	if json.Unmarshal(raw, &block.fields) != nil {
		return nil, false, invalidDelta()
	}
	block.text.WriteString(initial.Text)
	if raw := block.fields["citations"]; len(raw) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &block.citations) != nil {
			return nil, false, invalidDelta()
		}
	}
	block.thinking.WriteString(initial.Thinking)
	block.signature.WriteString(initial.Signature)
	p.blocks[index] = block
	if initial.Type == "text" && initial.Text != "" {
		return []Event{{Type: EventText, Text: initial.Text}}, false, nil
	}
	return nil, false, nil
}

func (p *messagesParser) stopBlock(index int) ([]Event, bool, error) {
	block := p.blocks[index]
	if block == nil {
		return nil, false, failure(ErrorInvalidResponse, 0, "Messages 结束了不存在的内容块", "")
	}
	delete(p.blocks, index)
	var events []Event
	changed := false
	switch block.kind {
	case "text":
		block.fields["text"], _ = json.Marshal(block.text.String())
		if len(block.citations) > 0 {
			block.fields["citations"], _ = json.Marshal(block.citations)
			var citations []Citation
			for _, raw := range block.citations {
				var citation struct {
					Type string `json:"type"`
					Citation
				}
				if json.Unmarshal(raw, &citation) != nil {
					return nil, false, invalidDelta()
				}
				if citation.Type == "web_search_result_location" {
					citations = append(citations, citation.Citation)
				}
			}
			if citations = CleanCitations(citations); len(citations) > 0 {
				events = append(events, Event{Type: EventCitations, Citations: citations})
			}
		}
		changed = true
	case "tool_use", "server_tool_use":
		if block.id == "" || block.name == "" {
			return nil, false, failure(ErrorInvalidResponse, 0, "Messages 工具调用缺少标识或名称", "")
		}
		input := block.arguments.String()
		if !block.hasArguments {
			input = string(block.fields["input"])
		}
		arguments, err := normalizedArguments(input)
		if err != nil {
			p.incompleteArguments = err
			return nil, false, nil
		}
		if arguments[0] != '{' {
			return nil, false, failure(ErrorInvalidResponse, 0, "Messages 工具参数不是 JSON 对象", "")
		}
		block.fields["input"] = arguments
		changed = true
		if block.kind == "tool_use" {
			events = append(events, Event{Type: EventToolCall, ToolCall: &ToolCall{ID: block.id, Name: block.name, Arguments: arguments}})
		} else if block.name == "web_search" {
			var input struct {
				Query string `json:"query"`
			}
			if json.Unmarshal(arguments, &input) != nil {
				return nil, false, invalidDelta()
			}
			if p.searches == nil {
				p.searches = map[string]string{}
			}
			p.searches[block.id] = input.Query
		}
	case "web_search_tool_result":
		var result struct {
			ToolUseID string          `json:"tool_use_id"`
			Content   json.RawMessage `json:"content"`
		}
		if json.Unmarshal(block.raw, &result) != nil || result.ToolUseID == "" {
			return nil, false, invalidDelta()
		}
		search := &Search{SearchID: result.ToolUseID, Query: p.searches[result.ToolUseID], Status: "completed", Results: []Citation{}}
		var items []struct {
			Type string `json:"type"`
			Citation
		}
		if json.Unmarshal(result.Content, &items) == nil && items != nil {
			for _, item := range items {
				if item.Type == "web_search_result" {
					search.Results = append(search.Results, item.Citation)
				}
			}
			search.Results = CleanCitations(search.Results)
		} else {
			var problem struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(result.Content, &problem) != nil || problem.Type != "web_search_tool_result_error" {
				return nil, false, invalidDelta()
			}
			search.Status, search.ErrorCode = "failed", "search_failed"
		}
		*search = CleanSearch(*search)
		events = append(events, Event{Type: EventSearch, Search: search})
	case "thinking":
		if block.changedThinking {
			block.fields["thinking"], _ = json.Marshal(block.thinking.String())
			changed = true
		}
		if block.changedSignature {
			block.fields["signature"], _ = json.Marshal(block.signature.String())
			changed = true
		}
	}
	if changed {
		block.raw, _ = json.Marshal(block.fields)
	}
	if p.rawBlocks == nil {
		p.rawBlocks = map[int]json.RawMessage{}
	}
	p.rawBlocks[index] = block.raw
	if block.kind != "text" && block.kind != "tool_use" {
		events = append(events, Event{Type: EventOpaque, Opaque: &OpaqueBlock{Protocol: ProtocolMessages, Data: block.raw}})
	}
	return events, false, nil
}

func newMessagesParser(request Request) *messagesParser {
	p := &messagesParser{blocks: map[int]*messageBlock{}, searches: map[string]string{}}
	// pause_turn 可能将结果移至下一次响应，查询词从同一端点的原始历史块关联。
	for _, message := range request.Messages {
		for _, raw := range protocolBlocks(message, ProtocolMessages) {
			var block struct {
				Type  string `json:"type"`
				ID    string `json:"id"`
				Name  string `json:"name"`
				Input struct {
					Query string `json:"query"`
				} `json:"input"`
			}
			if json.Unmarshal(raw, &block) == nil && block.Type == "server_tool_use" && block.Name == "web_search" {
				p.searches[block.ID] = block.Input.Query
			}
		}
	}
	return p
}

func orderedBlocks(protocol Protocol, blocks map[int]json.RawMessage) []OpaqueBlock {
	indices := make([]int, 0, len(blocks))
	for index := range blocks {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	result := make([]OpaqueBlock, 0, len(indices))
	for _, index := range indices {
		result = append(result, OpaqueBlock{Protocol: protocol, Data: blocks[index]})
	}
	return result
}

func (p *messagesParser) updateUsage(usage *messagesUsage) []Event {
	if usage == nil {
		return nil
	}
	if usage.Input != nil {
		p.usage.Input = usage.Input
	}
	if usage.Output != nil {
		p.usage.Output = usage.Output
	}
	if usage.CacheCreation != nil {
		p.usage.CacheCreation = usage.CacheCreation
	}
	if usage.CacheRead != nil {
		p.usage.CacheRead = usage.CacheRead
	}
	snapshot := &Usage{OutputTokens: p.usage.Output, CachedInputTokens: p.usage.CacheRead, CacheWriteTokens: p.usage.CacheCreation}
	if p.usage.Input != nil {
		total := *p.usage.Input
		if p.usage.CacheCreation != nil {
			total += *p.usage.CacheCreation
		}
		if p.usage.CacheRead != nil {
			total += *p.usage.CacheRead
		}
		snapshot.InputTokens = &total
	}
	return []Event{{Type: EventUsage, Usage: snapshot}}
}
