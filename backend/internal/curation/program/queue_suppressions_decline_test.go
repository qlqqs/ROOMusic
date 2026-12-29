package program_test

import (
	"context"
	"database/sql"

	"github.com/qlqq/roomusic/backend/internal/curation"
	"github.com/qlqq/roomusic/backend/internal/curation/model"
	"github.com/qlqq/roomusic/backend/internal/curation/program"
)

// curation/model 依赖本包，包内用例不能直接导入它，由外部测试包接上真实的拒绝入口。
func init() {
	program.DeclineArtistSuggestion = func(ctx context.Context, db *sql.DB, writer *curation.Writer, id, actor string) error {
		_, err := model.NewExceptionResolver(db, writer, nil).Decline(ctx, id, actor)
		return err
	}
}
