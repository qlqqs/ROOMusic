// Package diagnostics 提供进程诊断及凭据屏蔽。
package diagnostics

import (
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var (
	uriPattern        = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s<>"']+`)
	credentialPattern = regexp.MustCompile(`(?i)(?:\b(?:[a-z0-9_]*_)?(?:u|p|t|s|host|hostaddr|dbname|user|password|secret|token|key|apikey|authorization|cookie|sslmode|database_url|dsn)["']?\s*[:=]|\b(?:authorization\s*:\s*)?(?:basic|token|bearer)\s+\S+|\bsk-(?:ant-)?[a-z0-9_-]+|[^\s/:@]+:[^\s/@]+@[^\s/]+)`)
	// 只在词首识别绝对路径；保留 MIME 与普通相对路径中的斜杠。空格属于路径直到分隔符。
	pathPattern        = regexp.MustCompile(`(^|[\s=:"'(\[（：])(?:[A-Za-z]:[\\/]|/|\\\\)[^\r\n<>"'|,;)]*`)
	routePattern       = regexp.MustCompile(`^(?:[A-Z]+ )?/api(?:/[a-zA-Z0-9_{}.-]+)*/?$|^(?:[A-Z]+ )?/(?:healthz|readyz|metrics)/?$|^/rest/$`)
	clientRoutePattern = regexp.MustCompile(`^/$|^(/(\$[A-Za-z][A-Za-z0-9]*|\$|[a-z]+(-[a-z]+)*))+/?$`)

	// PrivateKeyBlock 匹配 PEM 私钥块，含缺少结尾标记的块。
	PrivateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|$)`)
	// PublicToken 匹配无键名的常见 GitHub、AWS 和 Slack 访问令牌。
	PublicToken = regexp.MustCompile(`(?i)\b(?:gh[pousr]_[a-z0-9_]{16,}|github_pat_[a-z0-9_]{16,}|AKIA[A-Z0-9]{16}|xox[baprs]-[a-z0-9-]{10,})\b`)
)

// Redactor 只做词法替换，不在日志路径上访问文件系统。
type Redactor struct{ roots []string }

func NewRedactor(roots ...string) *Redactor {
	clean := make([]string, 0, len(roots))
	for _, root := range roots {
		if filepath.IsAbs(root) {
			clean = append(clean, filepath.Clean(root))
		}
	}
	sort.Slice(clean, func(i, j int) bool { return len(clean[i]) > len(clean[j]) })
	return &Redactor{roots: clean}
}

// Path 对已知根保留相对路径；其它路径仅保留文件名。
func (r *Redactor) Path(path string) string {
	for _, root := range r.roots {
		rel, err := filepath.Rel(root, filepath.Clean(path))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			if rel == "." {
				return safeBase(root)
			}
			return filepath.ToSlash(rel)
		}
	}
	return safeBase(path)
}

// Text 在白名单字段上再次脱敏；无法安全拆分的凭据、带空格路径整体替换。
func (r *Redactor) Text(value string) string {
	return r.text(value, "")
}

func (r *Redactor) text(value, key string) string {
	if len(value) > 4096 {
		return "[omitted]"
	}
	if credentialPattern.MatchString(value) {
		return "[redacted]"
	}
	value = uriPattern.ReplaceAllString(value, "[redacted]")
	if key == "client_route" {
		if clientRoutePattern.MatchString(value) {
			return value
		}
		return "[redacted]"
	}
	if key == "route_template" && (value == "<unmatched>" || routePattern.MatchString(value)) {
		return value
	}
	return pathPattern.ReplaceAllString(value, "[redacted]")
}

func safeBase(path string) string {
	name := filepath.Base(strings.ReplaceAll(path, `\`, "/"))
	if credentialPattern.MatchString(name) {
		return "[redacted]"
	}
	if name == "/" || name == "." || name == "" {
		return "root"
	}
	return name
}

// RedactDeploymentValue 沿用日志的网址和凭据规则，保留诊断所需的挂载路径。
func RedactDeploymentValue(value string) string {
	if credentialPattern.MatchString(value) {
		return "[redacted]"
	}
	return uriPattern.ReplaceAllStringFunc(value, func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil {
			return "[redacted]"
		}
		return raw
	})
}

// RedactLogDetail 屏蔽日志原文中的凭据，并将结果限制在 2048 字节以内。
func RedactLogDetail(value string) string {
	value = PrivateKeyBlock.ReplaceAllString(value, "[redacted]")
	lines := strings.Split(value, "\n")
	for i, line := range lines {
		lines[i] = RedactDeploymentValue(PublicToken.ReplaceAllString(line, "[redacted]"))
	}
	value = strings.Join(lines, "\n")
	const maxBytes = 2048
	if len(value) <= maxBytes {
		return value
	}
	const ellipsis = "…"
	end := maxBytes - len(ellipsis)
	for end > 0 && !utf8.RuneStart(value[end]) {
		end--
	}
	return value[:end] + ellipsis
}
