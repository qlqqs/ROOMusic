package stewardtools

import (
	"encoding/json"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/backup"
	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/platform/config"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func Test手动备份方案预览按运行语言描述动作(t *testing.T) {
	registry := tool.NewRegistry()
	service := backup.NewService(config.Backup{Directory: t.TempDir()}, nil)
	for _, definition := range StewardTools(service, nil, nil) {
		if err := registry.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	for _, tc := range []struct {
		name   string
		locale i18n.Locale
		action string
	}{
		{"中文", i18n.ZhCN, "启动手动备份，完成后按现有保留规则清理；不可撤销"},
		{"英文", i18n.En, "Start a manual backup, then clean up backups using the current retention rules. This cannot be undone."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := i18n.WithLocale(t.Context(), tc.locale)
			preview, err := registry.PreviewCall(ctx, caller, "start_backup", json.RawMessage(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			if preview.Summary != tc.action || len(preview.Changes) != 1 ||
				preview.Changes[0].Field != "action" || preview.Changes[0].After != tc.action {
				t.Errorf("预览 = %+v，期望摘要和动作均为 %q", preview, tc.action)
			}
		})
	}
}
