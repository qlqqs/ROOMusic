package httpapi

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestConversationCapabilitiesMatchActualModelAndProtocol(t *testing.T) {
	settings := runtime.UserSettings{Model: "vision-model", Protocol: "responses", Probe: &runtime.ProbeResult{Result: json.RawMessage(`{"protocol":"responses","vision":"yes","models":[{"id":"vision-model","context_length":128000},{"id":"small","context_length":32768}]}`)}}
	for _, tc := range []struct {
		protocol, model string
		vision          bool
		window          int64
	}{
		{"responses", "vision-model", true, 128000},
		{"responses", "small", false, 32768},
		{"responses", "alias", false, 0},
		{"messages", "vision-model", false, 0},
	} {
		settings.Protocol = tc.protocol
		vision, window := conversationModelCapabilities(settings, tc.model)
		if vision != tc.vision || window != tc.window {
			t.Errorf("%s/%s 的能力=%t/%d，期望 %t/%d", tc.protocol, tc.model, vision, window, tc.vision, tc.window)
		}
	}
}

func TestPostgreSQLBackgroundContextWindow(t *testing.T) {
	f := newAPIFixture(t)
	actor := f.users["admin"]
	for _, tc := range []struct {
		name, probeProtocol, override, searchSource string
		want                                        int64
	}{
		{"跟随对话模型", "openai", "", "", 128000},
		{"覆盖整理模型", "openai", "small", "", 32768},
		{"覆盖模型未列出", "openai", "alias", "", 0},
		{"探测协议不同", "messages", "small", "", 0},
		{"原生搜索切换协议", "openai", "small", "native", 0},
		{"原生搜索匹配 Responses 探测", "responses", "small", "native", 32768},
		{"没有探测", "", "", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := runtime.UserSettingsInput{Endpoint: "https://example.invalid", Protocol: "openai", Model: "main",
				SearchSource: tc.searchSource, ClearProbe: tc.probeProtocol == ""}
			if tc.probeProtocol != "" {
				input.Probe = &runtime.ProbeResult{ProbedAt: time.Now(), Result: json.RawMessage(fmt.Sprintf(
					`{"protocol":%q,"native_search":"supported","models":[{"id":"main","context_length":128000},{"id":"small","context_length":32768}]}`, tc.probeProtocol))}
			}
			if _, err := f.store.SaveUserSettings(t.Context(), actor, input); err != nil {
				t.Fatal(err)
			}
			got, err := f.api.BackgroundContextWindow(t.Context(), actor, tc.override)
			if err != nil || got != tc.want {
				t.Fatalf("整理上下文窗口 %d，期望 %d，错误 %v", got, tc.want, err)
			}
		})
	}
}
