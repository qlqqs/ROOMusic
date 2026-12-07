package clientevents

import (
	"regexp"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
)

// clientCredentialKey 与前端 shared/diagnostics/redact.ts 的 SECRET_KEY 是同一条规则，改动时两边一起改。
// 不用诊断包的 CredentialKey：它按子串匹配 key，会抹掉接口数据里的 sort_key、group_key 等普通字段。
var clientCredentialKey = regexp.MustCompile(`(?i)password|passwd|secret|token|cookie|credential|cipher|api[_-]?key|private[_-]?key|custom[_-]?key|^key$|^pin$|^sig$|signature|^auth$|authorization|^code$`)

// redactValue 是浏览器端屏蔽之后的第二遍：凭据样式的键只留有没有值，认证头整项去掉，文本里的凭据换成 [redacted]。
func redactValue(value any) any {
	switch v := value.(type) {
	case string:
		return diagnostics.RedactCredentials(v)
	case []any:
		for i, item := range v {
			v[i] = redactValue(item)
		}
	case map[string]any:
		for key, item := range v {
			switch strings.ToLower(key) {
			case "authorization", "cookie", "set-cookie":
				delete(v, key)
			default:
				if clientCredentialKey.MatchString(key) {
					if item != nil && item != "" {
						v[key] = "[redacted]"
					}
				} else {
					v[key] = redactValue(item)
				}
			}
		}
	}
	return value
}
