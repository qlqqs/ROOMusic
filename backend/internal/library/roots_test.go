package library

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidatePathRegistrationBoundaries(t *testing.T) {
	base := realTestPath(t, t.TempDir())
	music := filepath.Join(base, "instance", "data-music")
	data := filepath.Join(base, "instance", "data")
	backup := filepath.Join(base, "archive", "backup")
	musicChild := filepath.Join(music, "album")
	dataChild := filepath.Join(data, "child")
	backupChild := filepath.Join(backup, "child")
	for _, path := range []string{musicChild, dataChild, backupChild} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(music, link); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "file.flac")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	reserved := []string{data, backup}
	if got, err := ValidatePath(music, reserved); err != nil || got != music {
		t.Fatalf("ValidatePath(%q) = %q, %v, want %q", music, got, err, music)
	}
	for _, test := range []struct {
		name string
		path string
	}{
		{"filesystem root", "/"},
		{"relative path", filepath.Base(music)},
		{"ordinary file", file},
		{"directory symlink", link},
		{"ancestor symlink", filepath.Join(link, filepath.Base(musicChild))},
		{"proc", "/proc"},
		{"proc child", "/proc/sys"},
		{"etc", "/etc"},
		{"etc child", "/etc/ssl"},
		{"data", data},
		{"data child", dataChild},
		{"data parent", filepath.Dir(data)},
		{"backup", backup},
		{"backup child", backupChild},
		{"backup parent", filepath.Dir(backup)},
		{"shared ancestor", base},
	} {
		t.Run(test.name, func(t *testing.T) {
			if filepath.IsAbs(test.path) {
				if _, err := os.Lstat(test.path); err != nil {
					t.Fatalf("invalid test fixture: %v", err)
				}
			}
			if got, err := ValidatePath(test.path, reserved); err == nil {
				t.Errorf("ValidatePath(%q) accepted %q", test.path, got)
			} else {
				for _, excluded := range []string{data, backup, "/proc", "/etc"} {
					if strings.Contains(err.Error(), excluded) {
						t.Errorf("rejection disclosed excluded path %q: %v", excluded, err)
					}
				}
			}
		})
	}
}
