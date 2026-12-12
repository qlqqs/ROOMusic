package embedded

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestCheckStartupUser(t *testing.T) {
	base := t.TempDir()
	data := filepath.Join(base, "data")
	pgRoot := filepath.Join(base, "pgdata")
	t.Setenv("ROOMUSIC_DATA_DIR", data)
	if err := os.Mkdir(pgRoot, 0700); err != nil {
		t.Fatal(err)
	}
	t.Run("普通用户可运行", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("此分支需要普通用户")
		}
		if err := checkStartupUser(pgRoot); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("root 检查数据目录和缺失时的 PG 数据根", func(t *testing.T) {
		if os.Geteuid() != 0 {
			t.Skip("此分支需要 root 修改合成目录属主")
		}
		if err := os.Chown(pgRoot, 1000, -1); err != nil {
			t.Fatal(err)
		}
		const message = "请以应用用户运行"
		if err := checkStartupUser(pgRoot); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("应用数据目录缺失时应拒绝 root 运行，实际 %v", err)
		}
		if err := os.Mkdir(data, 0700); err != nil {
			t.Fatal(err)
		}
		if err := checkStartupUser(pgRoot); err != nil {
			t.Fatalf("应优先检查 root 所有的应用数据目录：%v", err)
		}
		if err := os.Chown(data, 1000, -1); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(pgRoot, 0, -1); err != nil {
			t.Fatal(err)
		}
		if err := checkStartupUser(pgRoot); err == nil || !strings.Contains(err.Error(), message) {
			t.Fatalf("应用数据目录属主为普通用户时应拒绝 root 运行，实际 %v", err)
		}
	})
}

func TestPrepareDataDirectory(t *testing.T) {
	for _, test := range []struct {
		name       string
		files      []string
		fresh      bool
		wantError  string
		wantFiles  []string
		wantAbsent []string
	}{
		{
			name:      "继续使用现有内置库",
			files:     []string{"roomusic/PG_VERSION", "docker/postmaster.pid"},
			wantFiles: []string{"roomusic/PG_VERSION", "docker/postmaster.pid"},
		},
		{
			name:       "接管已停止的旧库",
			files:      []string{"docker/PG_VERSION", "roomusic.init/PG_VERSION"},
			wantFiles:  []string{"roomusic/PG_VERSION", "roomusic.init/PG_VERSION"},
			wantAbsent: []string{"docker"},
		},
		{
			name:       "拒绝接管运行中的旧库",
			files:      []string{"docker/PG_VERSION", "docker/postmaster.pid"},
			wantError:  "数据库目录正被旧的 postgres 进程使用",
			wantFiles:  []string{"docker/PG_VERSION", "docker/postmaster.pid"},
			wantAbsent: []string{"roomusic"},
		},
		{
			name:       "选择初始化新库",
			fresh:      true,
			wantAbsent: []string{"roomusic", "docker"},
		},
		{
			name:       "残留初始化目录不算已有库",
			files:      []string{"roomusic.init/PG_VERSION"},
			fresh:      true,
			wantFiles:  []string{"roomusic.init/PG_VERSION"},
			wantAbsent: []string{"roomusic", "docker"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			password := filepath.Join(root, "postgres_password")
			if !test.fresh {
				writeStorageFixture(t, password, "synthetic-password")
			}
			for _, rel := range test.files {
				writeStorageFixture(t, filepath.Join(root, rel), "synthetic "+filepath.Base(rel))
			}
			directory, fresh, err := prepareDataDirectory(root, password)
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("预期错误包含 %q，得到 %v", test.wantError, err)
				}
			} else if err != nil || directory != filepath.Join(root, "roomusic") || fresh != test.fresh {
				t.Fatalf("目录 = %q，新建 = %t，错误 = %v", directory, fresh, err)
			}
			for _, rel := range test.wantFiles {
				content, err := os.ReadFile(filepath.Join(root, rel))
				if err != nil || string(content) != "synthetic "+filepath.Base(rel) {
					t.Errorf("%s 未保留原始内容：%v", rel, err)
				}
			}
			for _, rel := range test.wantAbsent {
				requireStoragePathAbsent(t, filepath.Join(root, rel))
			}
		})
	}
}

func TestEnsurePassword(t *testing.T) {
	t.Run("新库生成密码", func(t *testing.T) {
		parent := filepath.Join(t.TempDir(), "private", "secrets")
		path := filepath.Join(parent, "postgres_password")
		if err := ensurePassword(path, false); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(parent)
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Errorf("新建密码上级目录权限 = %v，预期目录权限 0700", info.Mode())
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`^[0-9a-fA-F]{64}$`).Match(content) {
			t.Fatal("密码应由 64 位十六进制字符组成且不含换行")
		}
		info, err = os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0600 {
			t.Errorf("密码文件权限为 %04o，预期 0600", got)
		}
	})

	for _, directory := range []string{"roomusic", "docker"} {
		t.Run("已有库缺少密码/"+directory, func(t *testing.T) {
			root := t.TempDir()
			database := filepath.Join(root, directory, "PG_VERSION")
			writeStorageFixture(t, database, "18")
			password := filepath.Join(root, "postgres_password")
			const message = "数据库已存在但缺少密码文件 secrets/postgres_password，请从备份恢复该文件"
			if _, _, err := prepareDataDirectory(root, password); err == nil || err.Error() != message {
				t.Fatalf("预期错误 %q，得到 %v", message, err)
			}
			requireStoragePathAbsent(t, password)
			if _, err := os.Stat(database); err != nil {
				t.Fatalf("原数据库目录被移动：%v", err)
			}
		})
	}

	t.Run("保留已有密码文件", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "postgres_password")
		const password = "synthetic-password\n"
		writeStorageFixture(t, path, password)
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := ensurePassword(path, true); err != nil {
			t.Fatal(err)
		}
		after, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(before, after) || before.Mode() != after.Mode() ||
			!before.ModTime().Equal(after.ModTime()) || string(content) != password {
			t.Error("已有密码文件被改动")
		}
	})
}

func TestLockDataRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private", "pgdata")
	first, err := lockDataRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { first.Close() })
	info, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Errorf("新建数据根权限 = %v，预期目录权限 0700", info.Mode())
	}

	second, err := lockDataRoot(root)
	if second != nil {
		second.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "先停止应用") {
		t.Fatalf("重复加锁应提示先停止应用，得到 %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := lockDataRoot(root)
	if err != nil {
		t.Fatalf("释放后无法重新加锁：%v", err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

func writeStorageFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func requireStoragePathAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s 应不存在，得到 %v", filepath.Base(path), err)
	}
}
