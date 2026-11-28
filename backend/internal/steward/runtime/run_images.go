package runtime

import (
	"slices"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// 当轮请求保留完整工具结果；持久化的来源标记只记录供重放使用的图片名称。
func (s *runState) stageImages(content messageContent, attachments []tool.Attachment) {
	if len(attachments) == 0 {
		return
	}
	live := *modelMessage(content).Content[0].ToolResult
	for _, a := range attachments {
		live.Images = append(live.Images, provider.Image{MediaType: a.MIME, Data: a.Data, Label: a.Label})
		content.Source.ViewedImages = append(content.Source.ViewedImages, a.Label)
	}
	if s.pendingImages == nil {
		s.pendingImages = make(map[string]*provider.ToolResult)
	}
	s.pendingImages[live.CallID] = &live
}

// 仅替换最后一批工具结果。历史中的调用可能复用相同 ID，供后续重放的消息不能被修改。
func (s *runState) withPendingImages(req provider.Request) provider.Request {
	if len(s.pendingImages) == 0 {
		return req
	}
	req.Messages = slices.Clone(req.Messages)
	for i := len(req.Messages) - 1; i >= 0 && req.Messages[i].Role == provider.RoleTool; i-- {
		msg := &req.Messages[i]
		msg.Content = slices.Clone(msg.Content)
		for j, block := range msg.Content {
			if block.ToolResult != nil {
				if live := s.pendingImages[block.ToolResult.CallID]; live != nil {
					msg.Content[j].ToolResult = live
				}
			}
		}
	}
	return req
}
