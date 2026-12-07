// Package diagnostics 提供进程诊断及凭据屏蔽。
package diagnostics

import (
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// RedactFieldText 供公开诊断字段使用，屏蔽路径、网址和凭据。
func RedactFieldText(value string) string {
	return redactField(value, "")
}

const maxFieldBytes = 4096

func redactField(value, key string) string {
	if len(value) > maxFieldBytes {
		return "[omitted]"
	}
	if containsCredential(value) {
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

func containsCredential(value string) bool {
	return credentialPattern.MatchString(value) || embeddedSecret.MatchString(value) || publicToken.MatchString(value) || privateKeyBlock.MatchString(value)
}

// SensitiveTagKey 同时识别连接串和短参数（如 user=）的赋值语义。
func SensitiveTagKey(key string) bool {
	assignment := key + "="
	if len(assignment) > maxFieldBytes {
		return false
	}
	if containsCredential(assignment) {
		return true
	}
	// 标签名本身是完整路径或网址时，同样屏蔽它携带的值。
	for _, pattern := range []*regexp.Regexp{uriPattern, pathPattern} {
		if span := pattern.FindStringIndex(assignment); span != nil && span[0] == 0 && span[1] == len(assignment) {
			return true
		}
	}
	return false
}

func safeBase(path string) string {
	name := filepath.Base(strings.ReplaceAll(path, `\`, "/"))
	if credentialPattern.MatchString(name) || embeddedSecret.MatchString(name) {
		return "[redacted]"
	}
	if name == "/" || name == "." || name == "" {
		return "root"
	}
	return name
}

// redactDeploymentValue 沿用日志的网址和凭据规则，保留诊断所需的挂载路径。
func redactDeploymentValue(value string) string {
	value = publicToken.ReplaceAllString(value, "[redacted]")
	if credentialPattern.MatchString(value) || embeddedSecret.MatchString(value) {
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

// RedactCredentials 在整段文本中保留跨行屏蔽状态，供诊断和报告共享。
func RedactCredentials(value string) string {
	value = privateKeyBlock.ReplaceAllString(value, "[redacted]")
	lines := strings.Split(value, "\n")
	var state credentialLines
	for i, line := range lines {
		lines[i] = state.line(line, false)
	}
	return strings.Join(lines, "\n")
}

// RedactLogDetail 屏蔽日志原文中的凭据，并将结果限制在 2048 字节以内。
func RedactLogDetail(value string) string {
	value = RedactCredentials(value)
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

func RedactSetting(key, value string) string {
	if CredentialKey(key) {
		return "[redacted]"
	}
	return RedactCredentials(value)
}

type credentialLines struct {
	blockIndent int
	block       bool
	quote       byte
	privateKey  bool
}

func (r *credentialLines) line(line string, keepSettings bool) string {
	if r.privateKey || strings.Contains(line, "-----BEGIN ") && strings.Contains(line, "PRIVATE KEY-----") {
		r.privateKey = !(strings.Contains(line, "-----END ") && strings.Contains(line, "PRIVATE KEY-----"))
		return "[redacted]"
	}
	trim := strings.TrimSpace(line)
	indent := len(line) - len(strings.TrimLeft(line, " \t"))
	if r.quote != 0 {
		if closesQuote(line, r.quote) {
			r.quote = 0
		}
		return "[redacted]"
	}
	if r.block && (trim == "" || indent > r.blockIndent) {
		return "[redacted]"
	}
	r.block = false
	if keepSettings && (strings.HasPrefix(trim, "{") || strings.HasPrefix(trim, "[")) {
		if cleaned, err := redactJSONLine([]byte(line)); err == nil {
			return string(cleaned)
		}
	}
	m := assignment.FindStringSubmatch(line)
	if m != nil && CredentialKey(m[2]) {
		value := strings.TrimSpace(m[4])
		if len(value) > 0 && (value[0] == '\'' || value[0] == '"') && !closesQuote(value[1:], value[0]) {
			r.quote = value[0]
		}
		r.block, r.blockIndent = true, indent
		if keepSettings {
			return m[1] + m[2] + m[3] + "[redacted]"
		}
		return "[redacted]"
	}
	if embeddedSecret.MatchString(line) {
		r.block, r.blockIndent = true, indent
		return "[redacted]"
	}
	if keepSettings && m != nil && !credentialPattern.MatchString(line) {
		return m[1] + m[2] + m[3] + redactDeploymentValue(m[4])
	}
	return redactDeploymentValue(line)
}

func closesQuote(value string, quote byte) bool {
	escaped := false
	for i := 0; i < len(value); i++ {
		if !escaped && value[i] == quote {
			return true
		}
		escaped = !escaped && value[i] == '\\'
	}
	return false
}
