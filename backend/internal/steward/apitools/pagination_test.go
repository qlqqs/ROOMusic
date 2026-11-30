package apitools

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/identity"
	"github.com/qlqq/roomusic/backend/internal/steward/tool"
)

func TestStewardAPIShrinksOversizedPage(t *testing.T) {
	type pagination struct {
		Page  int `json:"page"`
		Size  int `json:"page_size"`
		Total int `json:"total"`
	}
	type item struct {
		ID       int    `json:"id"`
		Evidence string `json:"evidence"`
	}
	type response struct {
		Items      []item     `json:"items"`
		Pagination pagination `json:"pagination"`
	}
	for _, tc := range []struct {
		name, input   string
		evidenceBytes int
		requests      []pagination
	}{
		{"保留非首页的偏移", `{"page":2,"page_size":9,"state":"open"}`, 9000,
			[]pagination{{2, 9, 20}, {4, 3, 20}, {5, 3, 20}}},
		{"从接口默认页长缩页", `{"state":"open"}`, 9000,
			[]pagination{{1, 10, 20}, {1, 5, 20}, {2, 5, 20}}},
		{"单项超限仍截断", `{"page":1,"page_size":2,"state":"open"}`, 70000,
			[]pagination{{1, 2, 20}, {1, 1, 20}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests []pagination
			var lastPage []byte
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v1/admin/curation/unmatched", func(w http.ResponseWriter, r *http.Request) {
				query := r.URL.Query()
				page, size := 1, 10
				if raw := query.Get("page"); raw != "" {
					page, _ = strconv.Atoi(raw)
				}
				if raw := query.Get("page_size"); raw != "" {
					size, _ = strconv.Atoi(raw)
				}
				if page < 1 || size < 1 || query.Get("state") != "open" {
					t.Fatalf("缩页请求参数错误：%s", r.URL.RawQuery)
				}
				p := pagination{page, size, 20}
				requests = append(requests, p)
				body := response{Pagination: p}
				offset := (page - 1) * size
				for id := offset + 1; id <= min(offset+size, p.Total); id++ {
					body.Items = append(body.Items, item{id, strings.Repeat("x", tc.evidenceBytes)})
				}
				var err error
				lastPage, err = json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprint(w, string(lastPage))
			})
			registry := apiRegistry(t, mux)
			caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
			read := func(input string) tool.Result {
				t.Helper()
				got, err := registry.Invoke(t.Context(), caller, "api_list_unmatched", json.RawMessage(input))
				if err != nil {
					t.Fatal(err)
				}
				if len(got.Output) > tool.DefaultMaxOutputBytes {
					t.Fatalf("工具结果为 %d 字节，超过上限", len(got.Output))
				}
				return got
			}
			first := read(tc.input)
			if tc.evidenceBytes > tool.DefaultMaxOutputBytes {
				// 工具重编码 JSON 后，对重编码结果按字节截断。
				var decoded any
				if err := json.Unmarshal(lastPage, &decoded); err != nil {
					t.Fatal(err)
				}
				canonical, err := json.Marshal(decoded)
				if err != nil {
					t.Fatal(err)
				}
				var prefix string
				if !first.Truncated || json.Unmarshal(first.Output, &prefix) != nil || len(prefix) == 0 || !strings.HasPrefix(string(canonical), prefix) {
					t.Fatalf("单项超限应返回原 JSON 的字符串前缀，实际截断标志 %v、前缀 %d 字节", first.Truncated, len(prefix))
				}
			} else {
				check := func(result tool.Result, p pagination) pagination {
					t.Helper()
					var got response
					if err := json.Unmarshal(result.Output, &got); result.Truncated || err != nil {
						t.Fatalf("缩页应返回完整 JSON，截断 %v，解析错误 %v", result.Truncated, err)
					}
					if got.Pagination != p || len(got.Items) != p.Size {
						t.Fatalf("分页为 %+v、共 %d 项，期望 %+v", got.Pagination, len(got.Items), p)
					}
					for i, row := range got.Items {
						if row.ID != (p.Page-1)*p.Size+i+1 || len(row.Evidence) != tc.evidenceBytes {
							t.Fatalf("第 %d 项的编号 %d 或证据长度 %d 错误", i, row.ID, len(row.Evidence))
						}
					}
					return got.Pagination
				}
				p := check(first, tc.requests[1])
				check(read(fmt.Sprintf(`{"page":%d,"page_size":%d,"state":"open"}`, p.Page+1, p.Size)), tc.requests[2])
			}
			if !reflect.DeepEqual(requests, tc.requests) {
				t.Errorf("实际请求 %+v，期望 %+v", requests, tc.requests)
			}
		})
	}
}

func TestMatchCandidateOversizedTrackIsExplicit(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/admin/curation/releases/{id}/match-candidates/{external_id}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("disc") != "2" || r.URL.Query().Get("snapshot_id") != "snapshot" {
			t.Fatal("缩页时丢失了快照或碟号")
		}
		fmt.Fprintf(w, `{"pagination":{"page":1,"page_size":%s,"total":3},"items":[{"title":%q}]}`, r.URL.Query().Get("page_size"), strings.Repeat("x", tool.DefaultMaxOutputBytes))
	})
	caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
	_, err := apiRegistry(t, mux).Invoke(t.Context(), caller, "api_get_match_candidate", json.RawMessage(`{"id":"release","external_id":"edition","snapshot_id":"snapshot","source":"musicbrainz","disc":2,"page":1,"page_size":2}`))
	var failure *tool.Error
	if !errors.As(err, &failure) || failure.Code != "result_too_large" {
		t.Fatalf("过长的单曲行应报告可识别的错误，实际 %v", err)
	}
}
