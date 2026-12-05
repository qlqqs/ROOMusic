package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/steward/runtime"
)

func TestStewardQueuedInputSSE(t *testing.T) {
	const queuedID = "11111111-1111-4111-8111-111111111111"
	const messageID = "22222222-2222-4222-8222-222222222222"
	for _, tc := range []struct {
		name  string
		event runtime.Event
		body  string
	}{
		{
			name: "input_queued",
			event: runtime.Event{Seq: 47, Type: runtime.EventInputQueued, Queued: &runtime.QueuedInput{
				ID: queuedID, Text: "补充", Context: json.RawMessage(`{"page":{"kind":"other","path":"/albums"}}`),
				QueuedAt: time.Date(2026, 12, 3, 1, 2, 3, 0, time.UTC),
			}},
			body: `{"seq":47,"type":"input_queued","queued":{"id":"` + queuedID + `","text":"补充","context":{"page":{"kind":"other","path":"/albums"}},"queued_at":"2026-12-03T01:02:03Z"}}`,
		},
		{
			name:  "input_withdrawn",
			event: runtime.Event{Seq: 48, Type: runtime.EventInputWithdrawn, QueuedID: queuedID},
			body:  `{"seq":48,"type":"input_withdrawn","queued_id":"` + queuedID + `"}`,
		},
		{
			name:  "input_accepted",
			event: runtime.Event{Seq: 49, Type: runtime.EventInputAccepted, Step: 2, QueuedID: queuedID, MessageID: messageID},
			body:  `{"seq":49,"type":"input_accepted","step":2,"queued_id":"` + queuedID + `","message_id":"` + messageID + `"}`,
		},
		{
			name:  "input_returned",
			event: runtime.Event{Seq: 50, Type: runtime.EventInputReturned, QueuedIDs: []string{queuedID}},
			body:  `{"seq":50,"type":"input_returned","queued_ids":["` + queuedID + `"]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertRunEventSSE(t, tc.event, tc.body)
		})
	}
}

func TestStewardProgressSSE(t *testing.T) {
	startedAt := time.Date(2026, 12, 3, 1, 2, 3, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		event runtime.Event
		body  string
	}{
		{
			name:  "run_started",
			event: runtime.Event{Seq: 51, Type: runtime.EventRunStarted, StartedAt: &startedAt},
			body:  `{"seq":51,"type":"run_started","started_at":"2026-12-03T01:02:03Z"}`,
		},
		{
			name:  "step_limit",
			event: runtime.Event{Seq: 52, Type: runtime.EventDone, Step: 3, End: &runtime.RunEnd{Reason: runtime.EndStepLimit, StepLimit: 2}},
			body:  `{"seq":52,"type":"done","step":3,"end":{"reason":"step_limit","step_limit":2}}`,
		},
		{
			name:  "completed",
			event: runtime.Event{Seq: 53, Type: runtime.EventDone, Step: 1, End: &runtime.RunEnd{Reason: runtime.EndCompleted}},
			body:  `{"seq":53,"type":"done","step":1,"end":{"reason":"completed"}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertRunEventSSE(t, tc.event, tc.body)
		})
	}
}

func assertRunEventSSE(t *testing.T, event runtime.Event, body string) {
	t.Helper()
	w := httptest.NewRecorder()
	if err := (&Handlers{}).writeRunEvent(w, event, i18n.ZhCN); err != nil {
		t.Fatal(err)
	}
	prefix := fmt.Sprintf("id: %d\nevent: %s\ndata: ", event.Seq, event.Type)
	got := w.Body.String()
	if len(got) <= len(prefix)+2 || got[:len(prefix)] != prefix || got[len(got)-2:] != "\n\n" || !w.Flushed {
		t.Fatalf("SSE 帧格式或刷新错误：%q，flushed=%v", got, w.Flushed)
	}
	var actual, expected map[string]any
	if err := json.Unmarshal([]byte(got[len(prefix):len(got)-2]), &actual); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &expected); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(actual, expected) {
		t.Errorf("SSE 载荷 %v，期望 %v", actual, expected)
	}
}
