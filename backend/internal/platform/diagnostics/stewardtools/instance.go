package stewardtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const objectSchema = `{"type":"object","additionalProperties":false,"properties":{`

type queryInput struct {
	SQL   string
	Limit int
}

type snapshotInput struct {
	Filter string
	Limit  int
}

type environmentInput struct{ Paths []string }

func instanceTool[T any](name, description, schema string, run func(context.Context, T) (any, error)) tool.Definition {
	return tool.Definition{Name: name, Description: description, MinRole: tool.RoleAdmin, Scope: tool.ScopeRead, ReadOnly: true, Untrusted: true, MaxOutputBytes: diagnostics.MaxDiagnosticOutputBytes,
		Input: json.RawMessage(schema), Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(ctx context.Context, _ tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			var p T
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			result, err := run(ctx, p)
			if err != nil {
				return nil, err
			}
			return json.Marshal(result)
		},
	}
}

func instanceTools(s *diagnostics.Service) []tool.Definition {
	query := instanceTool("query_database", fmt.Sprintf("Run one read-only PostgreSQL statement to inspect the catalog, application data, locks, or pg_stat_activity. For masked tables query the <table>_masked view, where sensitive columns become <column>_present booleans. Returns up to %d rows by default.", diagnostics.DefaultQueryLimit),
		objectSchema+`"sql":{"type":"string","minLength":1},"limit":{"type":"integer","minimum":1,"maximum":500}},"required":["sql"]}`, func(ctx context.Context, p queryInput) (any, error) {
			result, err := s.QueryDatabase(ctx, p.SQL, p.Limit)
			if err != nil {
				return nil, queryError(err)
			}
			return result, nil
		})
	query.Available = func(context.Context, tool.Caller) bool { return s != nil && s.ReadOnlyDatabase != nil }
	definitions := []tool.Definition{query,
		instanceTool("get_runtime_snapshot", "Inspect goroutines grouped by stack and state, longest wait, memory and both database pools. Filter by function or package.", objectSchema+`"filter":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":500}}}`, func(ctx context.Context, p snapshotInput) (any, error) {
			return s.RuntimeSnapshot(p.Filter, p.Limit), nil
		}),
		instanceTool("get_runtime_environment", "Inspect effective deployment environment variables, mount points, process identity and Linux capabilities. Optionally check access to up to ten absolute paths without writing files.", objectSchema+`"paths":{"type":"array","maxItems":10,"items":{"type":"string","minLength":1,"maxLength":4096}}}}`, func(ctx context.Context, p environmentInput) (any, error) {
			return diagnosticInputResult(diagnostics.RuntimeEnvironment(ctx, p.Paths))
		}),
	}
	return append(definitions, fileTools(s)...)
}

func diagnosticInputResult(result any, err error) (any, error) {
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return nil, &tool.Error{Code: tool.CodeInvalidInput, Message: err.Error()}
	}
	return result, err
}
