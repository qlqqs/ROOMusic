package insights

import (
	"context"
	"net/http"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
)

// Enabled 与 Status 的开关一致，且不现算上报内容。
func TestPostgreSQLInsightsEnabledReadsOnlyTheSwitch(t *testing.T) {
	db, inputs, opts := newInsightsScheduler(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	makeInsightsDue(t, db)
	// 上报内容先取成员数，其余统计都在它之后，数它就知道有没有现算。
	accounts, reads := identity.NewGuard(db, false, ""), 0
	inputs.Accounts = insightsAccountsFunc(func(ctx context.Context) (int, int, error) {
		reads++
		return accounts.EnabledAccountCounts(ctx)
	})
	forced := opts
	forced.ForcedOff = true
	for _, tc := range []struct {
		name          string
		opts          Options
		enabled, want bool
	}{
		{"开启", opts, true, true}, {"关闭", opts, false, false}, {"部署层关闭", forced, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := New(db, inputs, opts).SetEnabled(t.Context(), tc.enabled); err != nil {
				t.Fatal(err)
			}
			reads = 0
			got, err := New(db, inputs, tc.opts).Enabled(t.Context())
			if err != nil || got != tc.want || reads != 0 {
				t.Errorf("Enabled 返回 %v、读取统计 %d 次，期望 %v、0 次，错误 %v", got, reads, tc.want, err)
			}
			status, err := New(db, inputs, tc.opts).Status(t.Context())
			if err != nil || status.Enabled != got || reads != 1 || len(status.Payload) == 0 {
				t.Errorf("Status 的开关 %v、读取统计 %d 次，期望与 Enabled 的 %v 相同并现算上报内容，错误 %v", status.Enabled, reads, got, err)
			}
		})
	}
}
