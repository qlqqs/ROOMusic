package stewardtools

import (
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

// 已删除的采样率策略 dsd：工具 schema 与处理函数都拒绝，不进入播放区服务。
func TestSetZoneSettingsRejectsDSDStrategy(t *testing.T) {
	var write tool.Definition
	for _, definition := range SettingsTools(nil, slog.New(slog.DiscardHandler)) {
		if definition.Name == "set_zone_settings" {
			write = definition
		}
	}
	input := func(strategy string) json.RawMessage {
		return json.RawMessage(`{"zone_id":"00000000-0000-4000-8000-000000000001","settings":{"sample_rate":{"strategy":"` + strategy + `","custom_rate":null,"filter":"linear_precise"}}}`)
	}
	if err := tool.ValidateInput(write.Input, input("none")); err != nil {
		t.Fatalf("合法策略被 schema 拒绝：%v", err)
	}
	if err := tool.ValidateInput(write.Input, input("dsd")); err == nil {
		t.Error("schema 接受了已删除的 dsd 策略")
	}
	// 调用者合法，旧实现放过 dsd 后会一路走进（这里为 nil 的）播放区服务。
	caller := tool.Caller{}
	caller.User.ID = "00000000-0000-4000-8000-000000000002"
	func() {
		defer func() {
			if recover() != nil {
				t.Error("dsd 通过了输入校验，进入了播放区服务")
			}
		}()
		_, err := write.Handler(t.Context(), caller, input("dsd"))
		var toolErr *tool.Error
		if !errors.As(err, &toolErr) || toolErr.Code != tool.CodeInvalidInput {
			t.Errorf("处理函数对 dsd 的结果 = %v，期望输入无效", err)

		}
	}()
}
