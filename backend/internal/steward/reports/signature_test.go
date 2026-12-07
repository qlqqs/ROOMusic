package reports

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

func TestSignature(t *testing.T) {
	base := map[string]any{"event": "scan.failed", "error_code": "io", "module": "scanner"}
	cases := []struct {
		name        string
		left, right map[string]any
		equal       bool
	}{
		{
			name: "只用事件、错误码和模块",
			left: base, right: map[string]any{"event": "scan.failed", "error_code": "io", "module": "scanner", "error_kind": "other", "msg": "不同消息", "request_id": "another-request"},
			equal: true,
		},
		{
			name: "缺少错误码时使用错误种类",
			left: base, right: map[string]any{"event": "scan.failed", "error_kind": "io", "module": "scanner"},
			equal: true,
		},
		{
			name: "模块不同",
			left: base, right: map[string]any{"event": "scan.failed", "error_code": "io", "module": "playback"},
		},
		{
			name: "三项都缺失时相同消息去重",
			left: map[string]any{"msg": "扫描失败"}, right: map[string]any{"msg": "扫描失败", "request_id": "another-request"},
			equal: true,
		},
		{
			name: "三项都缺失时区分不同消息",
			left: map[string]any{"msg": "扫描失败"}, right: map[string]any{"msg": "播放失败"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			left := Signature(diagnostics.LogRecord{Fields: tc.left})
			right := Signature(diagnostics.LogRecord{Fields: tc.right})
			if (left == right) != tc.equal {
				t.Errorf("签名 %q 和 %q 的相等结果与期望 %t 不符", left, right, tc.equal)
			}
		})
	}
}
