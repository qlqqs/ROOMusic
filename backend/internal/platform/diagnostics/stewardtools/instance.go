package stewardtools

import (
	"context"
	"encoding/json"

	"github.com/qlqq/roomusic/backend/internal/platform/diagnostics"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

const maxDiagnosticOutput = 256 << 10

type instanceInput struct {
	SQL      string
	Limit    int
	Filter   string
	Area     string
	Path     string
	Page     int
	PageSize int `json:"page_size"`
	Paths    []string
}

func instanceTool(name, description, schema string, run func(context.Context, instanceInput) (any, error)) tool.Definition {
	return tool.Definition{Name: name, Description: description, MinRole: tool.RoleAdmin, Scope: tool.ScopeRead, ReadOnly: true, Untrusted: true, MaxOutputBytes: maxDiagnosticOutput,
		Input: json.RawMessage(schema), Output: json.RawMessage(`{"type":"object"}`),
		Handler: func(ctx context.Context, _ tool.Caller, raw json.RawMessage) (json.RawMessage, error) {
			var p instanceInput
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

func InstanceTools(s *diagnostics.Service) []tool.Definition {
	const object = `{"type":"object","additionalProperties":false,"properties":{`
	const areaPath = `"area":{"type":"string","enum":["data","deploy"]},"path":{"type":"string","maxLength":4096}`
	query := instanceTool("query_database", "Run one read-only PostgreSQL statement to inspect the catalog, application data, locks, or pg_stat_activity. For masked tables query the <table>_masked view, where sensitive columns become <column>_present booleans. Returns up to 100 rows by default.",
		object+`"sql":{"type":"string","minLength":1},"limit":{"type":"integer","minimum":1,"maximum":500}},"required":["sql"]}`, func(ctx context.Context, p instanceInput) (any, error) {
			return queryDatabase(ctx, s.ReadOnlyDatabase, p)
		})
	query.Available = func(context.Context, tool.Caller) bool { return s != nil && s.ReadOnlyDatabase != nil }
	return []tool.Definition{query,
		instanceTool("get_runtime_snapshot", "Inspect goroutines grouped by stack and state, longest wait, memory and both database pools. Filter by function or package.", object+`"filter":{"type":"string"},"limit":{"type":"integer","minimum":1,"maximum":500}}}`, func(ctx context.Context, p instanceInput) (any, error) { return runtimeSnapshot(s, p), nil }),
		instanceTool("list_instance_directory", "List a page of files and directories under the instance data or deployment directory. Use a relative path, or omit it to list the root.", object+areaPath+`,"page":{"type":"integer","minimum":1,"maximum":2147483647},"page_size":{"type":"integer","minimum":1,"maximum":200}},"required":["area"]}`, func(ctx context.Context, p instanceInput) (any, error) { return instanceDirectory(ctx, s, p) }),
		instanceTool("read_instance_file", "Read up to 64 KiB of text or inspect binary file metadata in the instance data or deployment directory. Deployment settings are redacted and restricted directories and the instance key are protected.", object+areaPath+`},"required":["area","path"]}`, func(ctx context.Context, p instanceInput) (any, error) { return instanceFile(ctx, s, p) }),
		instanceTool("get_runtime_environment", "Inspect effective deployment environment variables, mount points, process identity and Linux capabilities. Optionally check access to up to ten absolute paths without writing files.", object+`"paths":{"type":"array","maxItems":10,"items":{"type":"string","minLength":1,"maxLength":4096}}}}`, runtimeEnvironment),
	}
}
