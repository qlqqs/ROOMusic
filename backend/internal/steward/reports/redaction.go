package reports

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
)

const maxDiagnosticRecords = 10

func (s *Service) redactor(ctx context.Context, public bool) (func(string) string, error) {
	if !public {
		return diagnostics.RedactCredentials, nil
	}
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
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, origin := range s.Origins {
		if u, e := url.Parse(origin); e == nil && u.Hostname() != "" {
			names = append(names, u.Hostname())
		}
	}
	return diagnostics.PublicTextFilter(names)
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
		records := s.Logs.Recent(diagnostics.LogFilter{MinLevel: slog.LevelWarn, Limit: diagnostics.MaxLogLimit})
		if signature == "" && request != "" {
			for _, r := range records {
				if r.Fields["request_id"] == request {
					signature = Signature(r)
					break
				}
			}
		}
		matched := 0
		for _, r := range records {
			if Signature(r) != signature {
				continue
			}
			raw, err := json.Marshal(r)
			if err != nil {
				return "", err
			}
			lines = append(lines, clean(string(raw)))
			matched++
			if matched == maxDiagnosticRecords {
				break
			}
		}
	}
	return strings.Join(lines, "\n"), nil
}
