package reports

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
)

var email = regexp.MustCompile("(?i)[a-z0-9.!#$%&'*+/=?^_" + "`" + "{|}~-]+@[a-z0-9-]+(?:\\.[a-z0-9-]+)*")

// 发布报告还要识别紧跟中文标点或反引号的路径。
var pathPunctuation = regexp.MustCompile("([，。；、：【（\x60])(/|[a-zA-Z]:[\\\\/]|\\\\\\\\)")

func (s *Service) redactor(ctx context.Context, public bool) (func(string) string, error) {
	cleanLine := diagnostics.RedactDeploymentValue
	if public {
		var err error
		cleanLine, err = s.publicLineRedactor(ctx)
		if err != nil {
			return nil, err
		}
	}
	return func(value string) string {
		value = diagnostics.PrivateKeyBlock.ReplaceAllString(value, "[redacted]")
		lines := strings.Split(value, "\n")
		for i, line := range lines {
			lines[i] = cleanLine(diagnostics.PublicToken.ReplaceAllString(line, "[redacted]"))
		}
		return strings.Join(lines, "\n")
	}, nil
}

func (s *Service) publicLineRedactor(ctx context.Context) (func(string) string, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT username FROM users WHERE username <> ''")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, regexp.QuoteMeta(name))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, origin := range s.Origins {
		if u, e := url.Parse(origin); e == nil && u.Hostname() != "" {
			names = append(names, regexp.QuoteMeta(u.Hostname()))
		}
	}
	sort.Slice(names, func(i, j int) bool { return len(names[i]) > len(names[j]) })
	var private *regexp.Regexp
	if len(names) > 0 {
		const boundary = `([^A-Za-z0-9_.-])`
		private, err = regexp.Compile(boundary + "(?i:" + strings.Join(names, "|") + ")" + boundary)
		if err != nil {
			return nil, err
		}
	}
	r := diagnostics.NewRedactor()
	return func(line string) string {
		line = pathPunctuation.ReplaceAllString(line, "${1} ${2}")
		line = r.Text(line)
		line = email.ReplaceAllString(line, "[redacted]")
		if private != nil {
			line = redactNames(line, private)
		}
		return line
	}, nil
}

func redactNames(line string, names *regexp.Regexp) string {
	// 两端的空格让行首和行尾也有可捕获的边界。
	padded := " " + line + " "
	var out strings.Builder
	copied := 1
	for start := 0; start < len(padded); {
		m := names.FindStringSubmatchIndex(padded[start:])
		if m == nil {
			break
		}
		// 仅替换两个边界之间的名字，把边界字符写回原文。
		begin, end := start+m[3], start+m[4]
		out.WriteString(padded[copied:begin])
		out.WriteString("[redacted]")
		copied = end
		// 保留一个字符供下一个名字判定左边界，共用分隔符的相邻名字均可命中。
		_, size := utf8.DecodeLastRuneInString(padded[:end])
		start = end - size
	}
	if copied == 1 {
		return line
	}
	out.WriteString(padded[copied : len(padded)-1])
	return out.String()
}

func Signature(r diagnostics.LogRecord) string {
	event, _ := r.Fields["event"].(string)
	code, _ := r.Fields["error_code"].(string)
	if code == "" {
		code, _ = r.Fields["error_kind"].(string)
	}
	module, _ := r.Fields["module"].(string)
	if event == "" && code == "" && module == "" {
		event, _ = r.Fields["msg"].(string)
	}
	raw, _ := json.Marshal([3]string{event, code, module})
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (s *Service) diagnosticText(ctx context.Context, signature, request string, clean func(string) string) (string, error) {
	migration, err := postgres.CurrentMigrationVersion(ctx, s.DB)
	if err != nil {
		return "", err
	}
	build := diagnostics.BuildSummary()
	runtime, err := json.Marshal(s.Runtime)
	if err != nil {
		return "", err
	}
	lines := []string{"version: " + build["version"], "commit: " + build["commit"], fmt.Sprintf("migration_version: %d", migration), "runtime: " + clean(string(runtime))}
	if s.Logs != nil {
		records := s.Logs.Recent(diagnostics.LogFilter{MinLevel: slog.LevelWarn, Limit: 200})
		if signature == "" && request != "" {
			for _, r := range records {
				if r.Fields["request_id"] == request {
					signature = Signature(r)
					break
				}
			}
		}
		for _, r := range records {
			if Signature(r) != signature {
				continue
			}
			raw, err := json.Marshal(r)
			if err != nil {
				return "", err
			}
			lines = append(lines, clean(string(raw)))
			if len(lines) == 14 {
				break
			}
		}
	}
	return strings.Join(lines, "\n"), nil
}
