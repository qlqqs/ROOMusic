package stewardtools

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestStewardStructuredFilterDocumentedToolInventory(t *testing.T) {
	raw, err := os.ReadFile("../../../../.trellis/spec/backend/steward-runtime-contracts.md")
	if err != nil {
		t.Fatal(err)
	}
	_, inventory, found := strings.Cut(string(raw), "\n## 3. 工具清单\n")
	if !found {
		t.Fatal("管家运行时合同缺少工具清单")
	}
	inventory, _, _ = strings.Cut(inventory, "\n## ")
	definitions := StewardTools(nil, nil)
	for _, name := range []string{"list_albums", "search_library"} {
		t.Run(name, func(t *testing.T) {
			for _, def := range definitions {
				if def.Name != name {
					continue
				}
				var input struct {
					Properties map[string]json.RawMessage `json:"properties"`
				}
				if err := json.Unmarshal(def.Input, &input); err != nil || input.Properties["where"] == nil {
					t.Fatalf("工具输入缺少 where，错误 %v", err)
				}
				for _, line := range strings.Split(inventory, "\n") {
					if strings.HasPrefix(line, "| `"+name+"` |") && strings.Contains(line, "`where`") && strings.Contains(line, "`matched_release_id`") && strings.Contains(line, "`matched`") {
						return
					}
				}
				t.Fatalf("工具清单中 %s 缺少 where 或命中结果说明", name)
			}
			t.Fatalf("工具定义缺少 %s", name)
		})
	}
}
