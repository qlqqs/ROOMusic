package diagnostics

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestSearchFilesTraversalBudgets(t *testing.T) {
	for _, limit := range []string{"entries", "bytes"} {
		t.Run(limit, func(t *testing.T) {
			dir := t.TempDir()
			service := &Service{DataDirectory: dir}
			path := dir
			if limit == "entries" {
				// 软链接也占遍历预算，使用不存在的目标可避免生成数千个有内容的文件。
				for i := range 4096 {
					if err := os.Symlink("absent", filepath.Join(dir, fmt.Sprintf("fixture-%04d", i))); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				path = filepath.Join(dir, "large.bin")
				if err := os.WriteFile(path, []byte{0}, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Truncate(path, (16<<20)+1); err != nil {
					t.Fatal(err)
				}
			}
			result, err := service.SearchFiles(t.Context(), SearchOptions{Path: path, Pattern: "synthetic"})
			if err != nil {
				t.Fatal(err)
			}
			got := result.(map[string]any)
			if got["truncated"] != true || got["limit"] != limit || len(got["matches"].([]fileMatch)) != 0 {
				t.Errorf("搜索预算结果为 %+v，期望截断原因为 %s", got, limit)
			}
		})
	}
}
