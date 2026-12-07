package reports

import (
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

func TestSignatureIgnoresLogDetail(t *testing.T) {
	fields := map[string]any{"event": "scan.failed", "error_code": "io", "module": "scanner"}
	first := diagnostics.LogRecord{Fields: fields, Detail: map[string]string{"error": "读取文件失败", "msg": "扫描中断"}}
	second := diagnostics.LogRecord{Fields: fields, Detail: map[string]string{"error": "写入文件失败", "msg": "扫描收尾失败"}}
	if left, right := Signature(first), Signature(second); left != right {
		t.Errorf("Fields 相同但 Detail 不同的两条记录签名不一致：%q 和 %q", left, right)
	}
}
