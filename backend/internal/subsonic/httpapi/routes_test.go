package httpapi

import (
	"strings"
	"testing"
	"time"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/subsonic/auth"
	"github.com/qlqq/roomusic/backend/internal/subsonic/protocol"
)

// 被限流不能冒充“用户名或密码错误”（40）：返回通用错误 0，消息带剩余秒数。
func TestAuthFailureThrottledIsGeneralErrorWithSeconds(t *testing.T) {
	for _, tc := range []struct {
		wait    time.Duration
		seconds string
	}{{time.Minute, "60 seconds"}, {1500 * time.Millisecond, "2 seconds"}, {time.Second, "1 second"}, {time.Nanosecond, "1 second"}} {
		response := authFailure(&identity.ThrottledError{Scope: "account", RetryAfter: tc.wait})
		if response.Error == nil || response.Error.Code != protocol.General || !strings.HasSuffix(response.Error.Message, "Try again in "+tc.seconds) {
			t.Fatalf("等待 %s 的限流响应：%+v", tc.wait, response.Error)
		}
	}
	for _, err := range []error{identity.ErrInvalidCredentials, auth.ErrDisabled} {
		if response := authFailure(err); response.Error == nil || response.Error.Code != protocol.InvalidCredentials {
			t.Fatalf("%v 应仍是错误 40：%+v", err, response.Error)
		}
	}
}
