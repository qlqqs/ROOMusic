// Package testsupport 提供跨 catalog 能力测试共用的投影状态夹具。
package testsupport

import (
	"context"
	"database/sql"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/catalog/internal/artistgraph"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/fieldlayers"
	"github.com/qlqq/roomusic/backend/internal/catalog/internal/searchindex"
	"github.com/qlqq/roomusic/backend/internal/catalog/textnorm"
)

type execContexter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// SetArtistProjectionVersionCurrent 让低层测试夹具使用当前代码的艺人投影版本。
// 生产启动流程负责版本登记；测试直接调用存储/扫描器时不会经过该流程。
// 艺人刷新可能连带刷新曲目搜索，因此同时对齐搜索投影版本。
func SetArtistProjectionVersionCurrent(ctx context.Context, db execContexter) error {
	if _, err := db.ExecContext(ctx, `UPDATE catalog_projection_state SET
 textnorm_version=$1,search_projection_version=$2,
 published_textnorm_version=$1,published_search_projection_version=$2
 WHERE capability='artists'`, textnorm.Version, artistgraph.Version); err != nil {
		return err
	}
	_, err := db.ExecContext(ctx, `UPDATE catalog_projection_state SET
 textnorm_version=$1,search_projection_version=$2,
 published_textnorm_version=$1,published_search_projection_version=$2
 WHERE capability='search'`, textnorm.Version, searchindex.ProjectionVersion)
	return err
}

// CompleteAttentionFixture 为直接写扫描事实的合成夹具补上识别结论，并走同一个字段投影入口。
func CompleteAttentionFixture(t testing.TB, db *sql.DB, ids ...string) {
	t.Helper()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
   SELECT 'release',id,1,'fixture','unmatched' FROM unnest($1::uuid[]) id
   ON CONFLICT(subject,target_id) DO UPDATE SET status=excluded.status WHERE curation_work_states.status<>excluded.status`, ids); err != nil {
		t.Fatal(err)
	}
	if err = fieldlayers.RefreshReleases(ctx, tx, ids); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// PendingArtworkFixture 让只核对字段、归组等问题的夹具保持封面待补齐。
func PendingArtworkFixture(t testing.TB, db *sql.DB, ids ...string) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), `INSERT INTO curation_work_states(subject,target_id,rule_version,input_digest,status)
		SELECT 'artwork',id,1,'fixture','pending' FROM unnest($1::uuid[]) id
		ON CONFLICT(subject,target_id) DO NOTHING`, ids)
	if err != nil {
		t.Fatal(err)
	}
}

// RefreshFieldLayers 为直接写 releases、tracks 等扫描事实的夹具重算取值表，显示读取才能看到这些值。
// 不传编号时重算全部发行。生产写入路径在各自事务里重算，不经过这里。
func RefreshFieldLayers(t testing.TB, db *sql.DB, releaseIDs ...string) {
	t.Helper()
	ctx := t.Context()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if len(releaseIDs) == 0 {
		rows, err := tx.QueryContext(ctx, `SELECT id::text FROM releases ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			releaseIDs = append(releaseIDs, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	if err = fieldlayers.RefreshReleases(ctx, tx, releaseIDs); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
