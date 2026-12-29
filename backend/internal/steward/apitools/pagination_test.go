package apitools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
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

// shrinkPages 用同一份条目回答列表与扫描报告两种分页，size 给出请求 pageSize 条时第 index 项的证据字节数。
type shrinkPages struct {
	total    int
	size     func(index, pageSize int) int
	report   bool
	requests [][2]int
}

func (s *shrinkPages) body(page, pageSize int) []byte {
	items := []any{}
	for i := (page - 1) * pageSize; i < min(page*pageSize, s.total); i++ {
		items = append(items, map[string]any{"id": i, "evidence": strings.Repeat("x", s.size(i, pageSize))})
	}
	list := map[string]any{"items": items, "pagination": map[string]int{"page": page, "page_size": pageSize, "total": s.total}}
	if s.report {
		list = map[string]any{"scan": strings.Repeat("s", 500), "added_albums": list}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		panic(err)
	}
	return raw
}

func (s *shrinkPages) serve(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	s.requests = append(s.requests, [2]int{page, pageSize})
	w.Write(s.body(page, pageSize))
}

// halved 是改前的缩页：每次把页长减半、对齐原页首项并重新读取，直到放得下。返回最后一页与重新读取的次数。
func (s *shrinkPages) halved(page, pageSize int) ([]byte, int) {
	out, retries, offset := s.body(page, pageSize), 0, (page-1)*pageSize
	for pageSize > 1 && len(out) > tool.DefaultMaxOutputBytes {
		pageSize /= 2
		for offset%pageSize != 0 {
			pageSize--
		}
		out, retries = s.body(offset/pageSize+1, pageSize), retries+1
	}
	return out, retries
}

// 缩页返回的一页与逐次减半相同，一般只重新读取一次。
func TestStewardAPIShrinkSkipsPagesThatCannotFit(t *testing.T) {
	even := func(bytes int) func(int, int) int { return func(int, int) int { return bytes } }
	random := rand.New(rand.NewPCG(1, 2))
	mixed := make([]int, 400)
	for i := range mixed {
		// 多数条目很小，少数很大，按平均值估算会估错。
		mixed[i] = random.IntN(3000)
		if random.IntN(12) == 0 {
			mixed[i] = 5000 + random.IntN(20000)
		}
	}
	type sample struct {
		name           string
		size           func(index, pageSize int) int
		page, pageSize int
		report         bool
		// halvings 是改前重新读取的次数，retries 是现在的次数。
		halvings, retries int
	}
	samples := []sample{
		{"条目大小相同", even(20000), 1, 100, false, 5, 1},
		{"非首页", even(9000), 3, 60, false, 3, 1},
		{"扫描报告的新增专辑", even(20000), 1, 100, true, 5, 1},
		{"大条目都在后半页", func(i, _ int) int {
			if i < 50 {
				return 100
			}
			return 9000
		}, 1, 100, false, 1, 1},
		{"首项最大", func(i, _ int) int {
			if i == 0 {
				return 50000
			}
			return 1000
		}, 1, 100, false, 3, 1},
		{"缩到单项", even(40000), 1, 100, false, 6, 1},
		// 重新读取的条目比首次大：估算放得下的 6 条实际放不下，继续减半。
		{"重新读取后变大", func(_, pageSize int) int {
			if pageSize == 100 {
				return 9000
			}
			return 15000
		}, 1, 100, false, 5, 2},
	}
	for page := 1; page <= 4; page++ {
		for _, pageSize := range []int{100, 75, 48, 35} {
			samples = append(samples, sample{fmt.Sprintf("大小不均第 %d 页每页 %d 条", page, pageSize),
				func(i, _ int) int { return mixed[i] }, page, pageSize, false, -1, 1})
		}
	}
	for _, tc := range samples {
		t.Run(tc.name, func(t *testing.T) {
			source := &shrinkPages{total: 400, size: tc.size, report: tc.report}
			want, halvings := source.halved(tc.page, tc.pageSize)
			if halvings == 0 || (tc.halvings >= 0 && halvings != tc.halvings) || len(want) > tool.DefaultMaxOutputBytes {
				t.Fatalf("样本逐次减半读取 %d 次、得到 %d 字节，与预期不符", halvings, len(want))
			}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/v1/admin/curation/unmatched", source.serve)
			mux.HandleFunc("GET /api/v1/scans/{id}/report", source.serve)
			name, input := "api_list_unmatched", fmt.Sprintf(`{"page":%d,"page_size":%d}`, tc.page, tc.pageSize)
			if tc.report {
				name, input = "api_get_scan_report", fmt.Sprintf(`{"id":"scan","page":%d,"page_size":%d}`, tc.page, tc.pageSize)
			}
			caller := tool.Caller{User: identity.User{Role: "admin"}, Source: tool.SourceChat}
			got, err := apiRegistry(t, mux).Invoke(t.Context(), caller, name, json.RawMessage(input))
			if err != nil || got.Truncated {
				t.Fatalf("缩页失败：截断 %v，错误 %v", got.Truncated, err)
			}
			if !bytes.Equal(got.Output, want) {
				t.Errorf("缩页结果 %d 字节，与逐次减半的 %d 字节不同；请求 %v", len(got.Output), len(want), source.requests)
			}
			if retries := len(source.requests) - 1; retries != tc.retries {
				t.Errorf("重新读取 %d 次，期望 %d 次（逐次减半要 %d 次）：%v", retries, tc.retries, halvings, source.requests)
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
