package embedded

import (
	"slices"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/config"
)

// 旧迁移在一个事务里逐个发行取 advisory 锁，内置库必须带上调高后的共享锁表参数启动。
func TestPostgresCommandSetsMaxLocksPerTransaction(t *testing.T) {
	command := postgresCommand(config.EmbeddedPostgres{BinDirectory: "/opt/pg/bin", SocketDirectory: "/run/roomusic"}, "/data/pg", nil, &processLog{})
	index := slices.Index(command.Args, "max_locks_per_transaction=512")
	if index < 1 || command.Args[index-1] != "-c" {
		t.Fatalf("启动参数缺少 -c max_locks_per_transaction=512：%q", command.Args)
	}
	count := 0
	for _, arg := range command.Args {
		if strings.HasPrefix(arg, "max_locks_per_transaction=") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("max_locks_per_transaction 出现 %d 次，期望 1 次：%q", count, command.Args)
	}
}
