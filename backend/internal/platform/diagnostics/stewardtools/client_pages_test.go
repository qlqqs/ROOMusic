package stewardtools

import (
	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics/clientevents"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
	"testing"
)

func TestDiagnosticClientTools(t *testing.T) {
	want := map[string]bool{"probe_client_page": true, "list_client_pages": true}
	for _, d := range ClientPageTools(nil) {
		if !want[d.Name] || d.MinRole != tool.RoleAdmin || d.Scope != tool.ScopeRead || !d.Untrusted || !d.ReadOnly {
			t.Errorf("工具 %s 的身份、范围或输出信任标记不符", d.Name)
		}
		delete(want, d.Name)
	}
	if len(want) != 0 {
		t.Errorf("缺少工具：%v", want)
	}
	for cause, code := range map[error]tool.ErrorCode{clientevents.ErrProbeInvalid: "invalid_probe", clientevents.ErrPageNotFound: "page_not_found", clientevents.ErrPageOffline: "page_offline", clientevents.ErrProbeTimeout: "page_timeout"} {
		checkInstanceError(t, probeError(t.Context(), cause), code, "")
	}
}
