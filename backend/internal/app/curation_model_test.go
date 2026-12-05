package app

import (
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/provider"
)

func Test后台模型失败原文和状态码提示(t *testing.T) {
	const original = "合成端点原文 / Synthetic endpoint detail"
	for _, tc := range []struct {
		name, message, zh, en string
	}{
		{"保留端点原文", original, original, original},
		{"使用双语状态码提示", "", "模型端点返回 HTTP 503", "The model endpoint returned HTTP 503."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := backgroundFailure(&provider.Error{Message: tc.message, StatusCode: http.StatusServiceUnavailable})
			if got == nil || got.Message != tc.zh || got.MessageEn != tc.en || got.Status != http.StatusServiceUnavailable {
				t.Fatalf("后台失败 = %+v，期望中文 %q、英文 %q 和 HTTP 503", got, tc.zh, tc.en)
			}
		})
	}
}
