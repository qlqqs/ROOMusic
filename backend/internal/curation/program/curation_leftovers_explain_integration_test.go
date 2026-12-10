package program

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

// 探针文件按文件名排序；每条写入在 EXPLAIN 自己的事务内回滚。
func TestPostgreSQLCurationLeftoversExplain(t *testing.T) {
	if os.Getenv("ROOMUSIC_CURATION_EXPLAIN") != "1" {
		t.Skip("设置 ROOMUSIC_CURATION_EXPLAIN=1 运行规模诊断")
	}
	dir := os.Getenv("ROOMUSIC_CURATION_PROBES")
	if !filepath.IsAbs(dir) {
		t.Fatal("ROOMUSIC_CURATION_PROBES 需要绝对目录")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	requirePendingRefreshOK(t, err)
	if len(files) == 0 {
		t.Fatal("缺少规模诊断探针")
	}
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "curation_leftovers_"))
	requirePendingRefreshOK(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	f := seedCurationScale(t, db)
	t.Log(f.seedCatalogIndexData(t))
	postgrestest.AnalyzeSchema(t, t.Context(), db)
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			query, err := os.ReadFile(file)
			requirePendingRefreshOK(t, err)
			probe := catalogIndexPlan{label: filepath.Base(file), query: string(query)}
			plan, err := explainCatalogPlan(t, db, probe, true)
			if scaleTimeout(err) {
				t.Log("执行超过 90 秒，记录估算计划")
				plan, err = explainCatalogPlan(t, db, probe, false)
			}
			requirePendingRefreshOK(t, err)
			requirePendingRefreshOK(t, os.WriteFile(file+".plan", []byte(plan+"\n"), 0644))
		})
	}
}
