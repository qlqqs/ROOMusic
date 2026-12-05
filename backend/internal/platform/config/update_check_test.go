package config

import (
	"strings"
	"testing"
)

func TestLoadUpdateCheckDisabled(t *testing.T) {
	const key = "ROOMUSIC_UPDATE_CHECK_DISABLED"
	for _, tc := range []struct {
		name, value string
		disabled    bool
		invalid     bool
	}{
		{name: "true", value: "true", disabled: true},
		{name: "false", value: "false"},
		{name: "空值"},
		{name: "非法值", value: "sometimes", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setRequired(t)
			t.Setenv(key, tc.value)
			cfg, err := Load()
			if tc.invalid {
				if err == nil || !strings.Contains(err.Error(), key) {
					t.Fatalf("Load() 错误 = %v，期望指出 %s 非法", err, key)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.UpdateCheckDisabled != tc.disabled {
				t.Errorf("UpdateCheckDisabled = %t，期望 %t", cfg.UpdateCheckDisabled, tc.disabled)
			}
		})
	}
}
