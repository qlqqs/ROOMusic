package config

import (
	"strings"
	"testing"
)

func TestLoadSonicAnalysis(t *testing.T) {
	for _, tc := range []struct {
		name, setting, embedPath, wantPath, invalidEnv string
		enabled                                        bool
	}{
		{name: "default", enabled: true, wantPath: "/usr/local/bin/roomusic-embed"},
		{name: "off", setting: "off", embedPath: "/opt/roomusic/roomusic-embed", wantPath: "/opt/roomusic/roomusic-embed"},
		{name: "invalid-switch", setting: "enabled", invalidEnv: "ROOMUSIC_SONIC_ANALYSIS"},
		{name: "relative-path", setting: "on", embedPath: "bin/roomusic-embed", invalidEnv: "ROOMUSIC_EMBED_PATH"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setRequired(t)
			t.Setenv("ROOMUSIC_SONIC_ANALYSIS", tc.setting)
			t.Setenv("ROOMUSIC_EMBED_PATH", tc.embedPath)
			settings, err := Load()
			if tc.invalidEnv != "" {
				if err == nil || !strings.Contains(err.Error(), tc.invalidEnv) {
					t.Fatalf("Load 错误 = %v，期望包含 %s", err, tc.invalidEnv)
				}
				return
			}
			if err != nil || settings.SonicAnalysis != tc.enabled || settings.EmbedPath != tc.wantPath {
				t.Fatalf("向量开关 = %t，路径 = %q，错误 = %v，期望 %t、%q", settings.SonicAnalysis, settings.EmbedPath, err, tc.enabled, tc.wantPath)
			}
		})
	}
}
