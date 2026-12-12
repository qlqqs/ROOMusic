package library

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/pathutil"
)

func MigrateLegacyPaths(ctx context.Context, database *sql.DB, share string) error {
	tx, err := database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, statement := range []string{
		`UPDATE library_roots SET path = $1 || substr(path, 7) WHERE path = '/music' OR path LIKE '/music/%'`,
		`UPDATE upload_batches SET root_path = $1 || substr(root_path, 7) WHERE root_path = '/music' OR root_path LIKE '/music/%'`,
	} {
		if _, err := tx.ExecContext(ctx, statement, share); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ValidatePath 规范化待登记的绝对路径，拒绝符号链接、系统目录和与程序自用目录重叠的路径。
func ValidatePath(input string, reservedPaths []string) (string, error) {
	boundary, err := libraryPathBoundary(reservedPaths)
	if err != nil {
		return "", err
	}
	return boundary.validate(input)
}

type pathBoundary struct {
	system   []string
	reserved []string
}

func libraryPathBoundary(reservedPaths []string) (pathBoundary, error) {
	var boundary pathBoundary
	for _, path := range []string{"/proc", "/sys", "/dev", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/boot", "/run", "/app"} {
		real, err := filepath.EvalSymlinks(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return boundary, err
		}
		boundary.system = append(boundary.system, real)
	}
	for _, path := range reservedPaths {
		if path == "" {
			continue
		}
		real, err := pathutil.ResolveForCreate(path)
		if err != nil {
			return boundary, err
		}
		boundary.reserved = append(boundary.reserved, real)
	}
	return boundary, nil
}

func (b pathBoundary) validate(input string) (string, error) {
	if !filepath.IsAbs(input) {
		return "", errors.New("expected absolute directory path")
	}
	clean := filepath.Clean(input)
	if !registeredRootAvailable(clean) || !b.permits(clean) {
		return "", errors.New("invalid library path")
	}
	return clean, nil
}

func (b pathBoundary) permits(path string) bool {
	if path == "/" {
		return false
	}
	for _, system := range b.system {
		if withinDirectory(system, path) {
			return false
		}
	}
	for _, reserved := range b.reserved {
		if withinDirectory(reserved, path) || withinDirectory(path, reserved) {
			return false
		}
	}
	return true
}

func withinDirectory(parent, path string) bool {
	return parent == path || strings.HasPrefix(path, strings.TrimSuffix(parent, "/")+"/")
}
