package provider

import (
	"encoding/base64"
	"slices"
)

// Image 的字节只在本次请求编码时使用。
type Image struct {
	MediaType string
	Data      []byte `json:"-"`
	Label     string
}

func imagePart(protocol Protocol, img Image) any {
	data := base64.StdEncoding.EncodeToString(img.Data)
	if protocol == ProtocolMessages {
		return map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": img.MediaType, "data": data}}
	}
	url := "data:" + img.MediaType + ";base64," + data
	if protocol == ProtocolResponses {
		return map[string]string{"type": "input_image", "image_url": url}
	}
	return map[string]any{"type": "image_url", "image_url": map[string]string{"url": url}}
}

func textPart(protocol Protocol, text string) any {
	kind := "text"
	if protocol == ProtocolResponses {
		kind = "input_text"
	}
	return map[string]string{"type": kind, "text": text}
}

func toolImageMessage(protocol Protocol, images []Image) any {
	parts := make([]any, 0, 2*len(images))
	for _, img := range images {
		parts = append(parts, textPart(protocol, "（工具结果附带的图片："+img.Label+"）"), imagePart(protocol, img))
	}
	return map[string]any{"role": RoleUser, "content": parts}
}

// 用户的看图请求把问题和图片放进同一条消息。
func userImageMessage(protocol Protocol, msg Message) (any, bool) {
	if msg.Role != RoleUser || !slices.ContainsFunc(msg.Content, func(b ContentBlock) bool { return b.Type == BlockImage }) {
		return nil, false
	}
	parts := make([]any, 0, len(msg.Content))
	for _, b := range msg.Content {
		switch b.Type {
		case BlockImage:
			parts = append(parts, imagePart(protocol, *b.Image))
		case BlockText:
			parts = append(parts, textPart(protocol, b.Text))
		}
	}
	return map[string]any{"role": RoleUser, "content": parts}, true
}

// 估算时只编码文字；每张图片另计固定开销，原请求仍持有完整的图。
func withoutImages(messages []Message) ([]Message, int64) {
	var copied []Message
	var count int64
	for i, msg := range messages {
		var blocks []ContentBlock
		for j, b := range msg.Content {
			if b.Type == BlockImage || (b.Type == BlockToolResult && b.ToolResult != nil && len(b.ToolResult.Images) > 0) {
				if blocks == nil {
					blocks = make([]ContentBlock, 0, len(msg.Content))
					blocks = append(blocks, msg.Content[:j]...)
				}
				if b.Type == BlockImage {
					count++
					continue
				}
				result := *b.ToolResult
				count += int64(len(result.Images))
				result.Images = nil
				b.ToolResult = &result
			}
			if blocks != nil {
				blocks = append(blocks, b)
			}
		}
		if blocks != nil {
			if copied == nil {
				copied = slices.Clone(messages)
			}
			copied[i].Content = blocks
		}
	}
	if copied != nil {
		messages = copied
	}
	return messages, count
}
