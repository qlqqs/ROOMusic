package model

import (
	"context"
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

type statusModelLauncher struct{ correctionUsageLauncher }

func (statusModelLauncher) Availability(context.Context, string, string) (Configuration, error) {
	return Configuration{Key: "synthetic-config", Model: "synthetic-model", Reason: "key_needs_reentry"}, nil
}

func Test模型状态提示按请求语言显示(t *testing.T) {
	db := sql.OpenDB(correctionUsageDB{})
	t.Cleanup(func() { _ = db.Close() })
	s := NewScheduler(db, curation.NewWriter(db, "", nil), curation.NewSources(db), statusModelLauncher{}, nil, Options{})
	for _, tc := range []struct {
		name         string
		locale       i18n.Locale
		hint, detail string
	}{
		{"中文", i18n.ZhCN, "使用本机模型时，发送与回复之和不要超过模型服务实际加载的上下文长度。", "模型密钥需要重新输入"},
		{"英文", i18n.En, "For a local model, keep the tokens sent plus the reply within the context length loaded by the model service.", "Enter the model API key again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 模拟手动艺人整理，沿用夹具中未启用自动整理的设置。
			ctx := curation.WithArtistWebActor(t.Context(), "synthetic-admin")
			status, err := s.RedoModelStatus(i18n.WithLocale(ctx, tc.locale))
			if err != nil {
				t.Fatal(err)
			}
			if status.ContextHint != tc.hint {
				t.Errorf("上下文提示 = %q，期望 %q", status.ContextHint, tc.hint)
			}
			if status.ReasonDetail == nil || *status.ReasonDetail != tc.detail {
				t.Errorf("原因详情 = %+v，期望 %q", status.ReasonDetail, tc.detail)
			}
		})
	}
}
