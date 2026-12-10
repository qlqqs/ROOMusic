package program

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

// 每个目录 20 首，含跨目录 CUE 和一个已被同路径在库来源替代的缺失来源。
const scanLockFixtureSQL = `
CREATE FUNCTION fixture_id(text,int) RETURNS uuid IMMUTABLE LANGUAGE sql AS 'SELECT md5($1 || $2)::uuid';
INSERT INTO library_roots(id,path,status,revision)
 SELECT fixture_id('root',n),'/synthetic/root-'||n,'active',1 FROM generate_series(0,3) n;
INSERT INTO scan_runs(id,status,started_at) VALUES(fixture_id('scan',1),'running','2026-01-02');
INSERT INTO release_groups(id) SELECT fixture_id('group',n) FROM generate_series(0,4899) n;
INSERT INTO releases(id,group_id,title,artist,source_root_id,relative_directory)
 SELECT fixture_id('release',n),fixture_id('group',n),'合成发行'||n,'合成艺人',fixture_id('root',n%4),'dir-'||n FROM generate_series(0,4899) n;
INSERT INTO media(id,release_id,position) SELECT fixture_id('medium',n),fixture_id('release',n),1 FROM generate_series(0,4899) n;
WITH source AS (SELECT n,n/20 AS d,n%20 AS pos FROM generate_series(0,97999) n)
INSERT INTO tracks(id,medium_id,position,title,artist,source_root_id,relative_path,source_status,observed_at,
 source_identity,source_kind,cue_sheet_path,cue_parent_relative_path,source_size)
SELECT fixture_id('track',n),fixture_id('medium',d),pos+1,'曲目'||n,'艺人',fixture_id('root',d%4),
 'dir-'||d||'/'||(CASE WHEN pos=19 THEN 0 ELSE pos END)||'.flac',
 CASE WHEN pos=19 THEN 'missing' ELSE 'present' END,
 CASE WHEN d=42 AND pos<5 THEN '2026-01-03'::timestamptz ELSE '2026-01-01'::timestamptz END,
 CASE WHEN pos<>19 THEN 'bound-'||n END,CASE WHEN pos=4 THEN 'cue_virtual' ELSE 'physical' END,
 CASE WHEN pos=4 THEN 'dir-'||d||'/album.cue' END,CASE WHEN pos=4 THEN 'audio-'||d||'/parent.flac' END,1234
FROM source;`

func TestPostgreSQLScanLockExplain(t *testing.T) {
	if os.Getenv("ROOMUSIC_CURATION_EXPLAIN") != "1" {
		t.Skip("设置 ROOMUSIC_CURATION_EXPLAIN=1 运行扫描规模诊断")
	}
	output := os.Getenv("ROOMUSIC_CURATION_EXPLAIN_OUTPUT")
	if !filepath.IsAbs(output) {
		t.Fatal("ROOMUSIC_CURATION_EXPLAIN_OUTPUT 需要绝对路径")
	}
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "scan_lock_"))
	requirePendingRefreshOK(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(t.Context(), scanLockFixtureSQL)
	requirePendingRefreshOK(t, err)
	var root, scan, release string
	err = db.QueryRowContext(t.Context(), `SELECT fixture_id('root',2),fixture_id('scan',1),fixture_id('release',46)`).Scan(&root, &scan, &release)
	requirePendingRefreshOK(t, err)
	roots, dirs := []string{root}, []string{"dir-42"}
	coverage := fmt.Sprintf(`{"%s":["dir-42"]}`, root)
	var report strings.Builder
	for _, stage := range []string{"before", "after"} {
		migration := "0180_scan_directories.down.sql"
		args := map[string][]any{
			"K1": {coverage}, "K2": {roots, scan, []string{release}}, "K3": {roots, scan, coverage},
			"K5": {roots, coverage}, "K7": {root, dirs},
		}
		if stage == "after" {
			migration = "0180_scan_directories.sql"
			args["K1"] = []any{roots, dirs}
			args["K3"] = []any{[]string{}, roots, dirs, scan}
			args["K5"] = []any{[]string{}, roots, dirs}
		}
		ddl, err := migrations.Files.ReadFile(migration)
		requirePendingRefreshOK(t, err)
		_, err = db.ExecContext(t.Context(), string(ddl))
		requirePendingRefreshOK(t, err)
		postgrestest.AnalyzeSchema(t, t.Context(), db)
		probes, err := os.ReadFile(filepath.Join("testdata", "scan-lock", stage+".sql"))
		requirePendingRefreshOK(t, err)
		fmt.Fprintf(&report, "\n# %s\n", stage)
		for _, section := range strings.Split(string(probes), "-- plan ")[1:] {
			label, query, _ := strings.Cut(section, "\n")
			writeCatalogPlan(t, &report, db, catalogIndexPlan{label, query, args[label]})
		}
	}
	requirePendingRefreshOK(t, os.WriteFile(output, []byte(report.String()), 0644))
}
