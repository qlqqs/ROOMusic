package backup

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func (s *Service) DumpLegacy(ctx context.Context) (*os.File, error) {
	address, env, err := connectionArguments(s.settings.DatabaseURL)
	if err != nil {
		return nil, err
	}
	partial, err := os.CreateTemp(s.settings.Directory, ".roomusic-legacy-migration-*.partial.dump")
	if err != nil {
		return nil, failure("directory", "not_writable")
	}
	defer os.Remove(partial.Name())
	defer partial.Close()
	args := []string{"--format=custom", "--no-password", "--no-privileges", "--dbname=" + address}
	if err := s.command(ctx, "pg_dump", "pg_dump", args, env, nil, partial); err != nil {
		return nil, err
	}
	if err := s.verify(ctx, partial, env, io.Discard); err != nil {
		return nil, err
	}
	if err := partial.Sync(); err != nil {
		return nil, err
	}
	name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(partial.Name()), "."), ".partial.dump") + ".dump"
	path := filepath.Join(s.settings.Directory, name)
	if err := os.Link(partial.Name(), path); err != nil {
		return nil, err
	}
	if err := syncDirectory(s.settings.Directory); err != nil {
		return nil, err
	}
	return os.Open(path)
}

func (s *Service) RestoreLegacy(ctx context.Context, archive *os.File) error {
	return s.restoreArchive(ctx, archive)
}
