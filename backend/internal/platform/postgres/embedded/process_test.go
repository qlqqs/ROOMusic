package embedded

import (
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

func TestPostgresCommandParameters(t *testing.T) {
	command := postgresCommand(config.EmbeddedPostgres{
		BinDirectory: "/opt/pg/bin", SocketDirectory: "/run/roomusic", SharedBuffers: "1024MB", MaxWALSize: "4GB",
	}, "/data/pg", nil, &processLog{})
	for _, want := range []string{
		// 旧迁移在一个事务里逐个发行取 advisory 锁，内置库必须带上调高后的共享锁表参数启动。
		"max_locks_per_transaction=2048",
		"default_toast_compression=lz4",
		"wal_compression=lz4",
		"shared_buffers=1024MB",
		"max_wal_size=4GB",
	} {
		name, _, _ := strings.Cut(want, "=")
		t.Run(name, func(t *testing.T) {
			index := slices.Index(command.Args, want)
			if index < 1 || command.Args[index-1] != "-c" {
				t.Fatalf("启动参数缺少 -c %s：%q", want, command.Args)
			}
			count := 0
			for _, arg := range command.Args {
				if strings.HasPrefix(arg, name+"=") {
					count++
				}
			}
			if count != 1 {
				t.Fatalf("%s 出现 %d 次，期望 1 次：%q", name, count, command.Args)
			}
		})
	}
}
