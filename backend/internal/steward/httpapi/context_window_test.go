package httpapi

import (
	"encoding/json"
	"testing"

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
