package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func temporaryMusicToolError() error {
	return &tool.Error{Code: "source_unavailable", SourceRetryAt: new(time.Time)}
}

func TestMusicReadRetryEligibility(t *testing.T) {
	now := time.Now().UTC()
	for _, err := range []error{errors.New("来源响应无效"), &tool.Error{Code: tool.CodeInvalidInput}, &tool.Error{Code: tool.CodeTargetNotFound},
		&tool.Error{Code: "rate_limited", QuotaResetsAt: &now},
		&tool.Error{Code: "source_unavailable"}, errors.Join(context.Canceled, temporaryMusicToolError())} {
		if when := nextMusicRead(err, now, 0); !when.IsZero() {
			t.Fatalf("%v 被排入补查 %v", err, when)
		}
	}
	transient := temporaryMusicToolError()
	if at := nextMusicRead(transient, now, 0); !at.Equal(now.Add(30 * time.Second)) {
		t.Fatalf("短暂断线补查时间 %v", at)
	}
	later := now.Add(time.Hour)
	if at := nextMusicRead(&tool.Error{Code: "rate_limited", SourceRetryAt: &later}, now, 1); !at.Equal(later) {
		t.Fatalf("限流期限 %v", at)
	}
	if at := nextMusicRead(transient, now, len(musicReadDelays)); !at.IsZero() {
		t.Fatalf("用尽后仍排在 %v", at)
	}
}

func TestMusicReadRetryBoundedOutput(t *testing.T) {
	for _, size := range []int{40, tool.DefaultMaxOutputBytes - len(`{"title":""}`), 2 * tool.DefaultMaxOutputBytes} {
		raw, _ := json.Marshal(map[string]string{"title": strings.Repeat("曲", size/3) + strings.Repeat("x", size%3)})
		result := tool.BoundResult(raw, true)
		out, truncated := recoveredMusicOutput(result)
		var shape struct {
			Retried bool   `json:"retried"`
			Preview string `json:"preview"`
			Title   string `json:"title"`
		}
		if err := json.Unmarshal(out, &shape); err != nil || !shape.Retried || len(out) > tool.DefaultMaxOutputBytes ||
			(size > 40 && (!truncated || shape.Preview == "")) || (size == 40 && (truncated || shape.Title == "")) {
			t.Fatalf("补查输出 %d → %d 字节，截断 %v，err %v", size, len(out), truncated, err)
		}
	}
}
