package config

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/sysmem"
)

type EmbeddedPostgres struct {
	DataRoot           string
	SocketDirectory    string
	PasswordFile       string
	BinDirectory       string
	HBAFile            string
	SharedBuffers      string
	WorkMem            string
	MaintenanceWorkMem string
	MaxWALSize         string
}

func UseEmbeddedPostgres() bool {
	return strings.TrimSpace(os.Getenv("ROOMUSIC_DATABASE_URL")) == ""
}

func embeddedPasswordFile() string {
	return cmp.Or(os.Getenv("ROOMUSIC_DB_PASSWORD_FILE"), "/run/secrets/postgres_password")
}

func embeddedSocketDirectory() (string, error) {
	directory := cmp.Or(os.Getenv("ROOMUSIC_PG_SOCKET_DIR"), "/tmp/roomusic-postgres")
	if !filepath.IsAbs(directory) {
		return "", fmt.Errorf("ROOMUSIC_PG_SOCKET_DIR 必须是绝对路径")
	}
	if len(directory+"/.s.PGSQL.5432") > 107 {
		return "", fmt.Errorf("ROOMUSIC_PG_SOCKET_DIR 加上 /.s.PGSQL.5432 不能超过 107 字节")
	}
	return directory, nil
}

func pgBinDirectory() (string, error) {
	bin := strings.TrimSpace(os.Getenv("ROOMUSIC_PG_BIN_DIR"))
	if bin != "" && !filepath.IsAbs(bin) {
		return "", fmt.Errorf("ROOMUSIC_PG_BIN_DIR 必须是绝对路径")
	}
	return bin, nil
}

func LoadEmbeddedPostgres() (EmbeddedPostgres, error) {
	socket, err := embeddedSocketDirectory()
	if err != nil {
		return EmbeddedPostgres{}, err
	}
	bin, err := pgBinDirectory()
	if err != nil {
		return EmbeddedPostgres{}, err
	}
	return EmbeddedPostgres{
		DataRoot:           cmp.Or(os.Getenv("ROOMUSIC_PG_DATA_ROOT"), "/var/lib/postgresql/18"),
		SocketDirectory:    socket,
		PasswordFile:       embeddedPasswordFile(),
		BinDirectory:       bin,
		HBAFile:            cmp.Or(os.Getenv("ROOMUSIC_PG_HBA_FILE"), "/app/postgres/pg_hba.conf"),
		SharedBuffers:      cmp.Or(os.Getenv("ROOMUSIC_PG_SHARED_BUFFERS"), defaultSharedBuffers(os.ReadFile)),
		WorkMem:            cmp.Or(os.Getenv("ROOMUSIC_PG_WORK_MEM"), "16MB"),
		MaintenanceWorkMem: cmp.Or(os.Getenv("ROOMUSIC_PG_MAINTENANCE_WORK_MEM"), "256MB"),
		MaxWALSize:         cmp.Or(os.Getenv("ROOMUSIC_PG_MAX_WAL_SIZE"), "4GB"),
	}, nil
}

// defaultSharedBuffers 取可用内存的八分之一，限在 256MB–2GB；读不到内存信息时用 512MB。
func defaultSharedBuffers(readFile func(string) ([]byte, error)) string {
	available, ok := sysmem.Available(readFile)
	if !ok {
		return "512MB"
	}
	return fmt.Sprintf("%dMB", min(max(available/8>>20, 256), 2048))
}
