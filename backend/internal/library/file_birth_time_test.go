package library

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFileBirthTime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "track.flac")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got := fileBirthTime(path, info)
	if got.IsZero() || got.After(time.Now()) {
		t.Errorf("文件建立时间 %v 应为非零值且不晚于当前时间", got)
	}
	if got.Location() != time.UTC || got.Nanosecond()%1000 != 0 {
		t.Errorf("文件建立时间 %v 应使用 UTC 并截到微秒", got)
	}
}
