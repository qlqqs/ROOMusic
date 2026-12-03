package provider

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"unicode"
)

// VisionSupport 仅描述这次测试所选模型与协议的看图能力。
type VisionSupport string

const (
	VisionUnknown VisionSupport = "unknown"
	VisionYes     VisionSupport = "yes"
	VisionNo      VisionSupport = "no"
)

// 8×8 的纯红 RGB PNG。
//
//go:embed probe_red.png
var probeRedPNG []byte

func (a *adapter) probeVision(ctx context.Context, model string) VisionSupport {
	req := Request{Model: model, MaxOutputTokens: 32, noCacheControl: true, Messages: []Message{{Role: RoleUser, Content: []ContentBlock{
		{Type: BlockText, Text: "这张纯色图片是什么颜色？请从红、绿、蓝、黑、白中选择，只回答一个词。"},
		{Type: BlockImage, Image: &Image{MediaType: "image/png", Data: probeRedPNG}},
	}}}}
	stream, err := a.openStream(SingleAttempt(ctx), req)
	if err != nil {
		return visionFailure(err)
	}
	defer stream.Close()
	var answer strings.Builder
	for {
		event, err := stream.Next()
		if err != nil {
			return visionFailure(err)
		}
		switch event.Type {
		case EventText:
			answer.WriteString(event.Text)
		case EventDone:
			if event.Finish.Reason != FinishNormal {
				return VisionUnknown
			}
			color := strings.TrimFunc(answer.String(), func(r rune) bool {
				return unicode.IsSpace(r) || unicode.IsPunct(r)
			})
			if color == "红" || color == "红色" || strings.EqualFold(color, "red") {
				return VisionYes
			}
			return VisionNo
		}
	}
}

func visionFailure(err error) VisionSupport {
	var e *Error
	if errors.As(err, &e) && e.StatusCode >= 400 && e.StatusCode < 500 && e.Kind == ErrorOther && e.Class != "provider_quota" {
		detail := strings.ToLower(e.Code + " " + e.parameter + " " + e.Message)
		for _, hint := range []string{"image", "vision", "multimodal", "图片", "图像", "text only", "text-only"} {
			if strings.Contains(detail, hint) {
				return VisionNo
			}
		}
	}
	return VisionUnknown
}
