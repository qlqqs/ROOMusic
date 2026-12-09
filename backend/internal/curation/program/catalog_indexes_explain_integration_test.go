package program

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
	"github.com/qlqq/roomusic/backend/migrations"
)

const explainCatalogIndex = "EXPLAIN (ANALYZE, BUFFERS) "

func catalogIndexPlans(t *testing.T, version int) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(fmt.Sprintf("testdata/catalog-indexes/%d.sql", version))
	requirePendingRefreshOK(t, err)
	plans := make(map[string]string)
	for _, section := range strings.Split(string(raw), "-- plan ")[1:] {
		name, statement, _ := strings.Cut(section, "\n")
		plans[name] = strings.TrimSpace(statement)
	}
	return plans
}

func readCatalogPlan(rows *sql.Rows, err error) (string, error) {
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), rows.Err()
}

type catalogIndexPlan struct {
	label, query string
	args         []any
}

func explainCatalogPlan(t *testing.T, db *sql.DB, probe catalogIndexPlan, analyze bool) (string, error) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// 让延迟外键的检查进入 EXPLAIN 触发器计时。
	if _, err := tx.ExecContext(t.Context(), "SET CONSTRAINTS ALL IMMEDIATE"); err != nil {
		return "", err
	}
	timeout := "90s"
	if strings.HasPrefix(probe.label, "S9 全部重试") || strings.HasPrefix(probe.label, "S14 ") ||
		strings.HasPrefix(probe.label, "S8/S13 ") {
		timeout = "6min"
	}
	if _, err := tx.ExecContext(t.Context(), "SET LOCAL statement_timeout='"+timeout+"'"); err != nil {
		return "", err
	}
	prefix := explainCatalogIndex
	if !analyze {
		prefix = "EXPLAIN "
	}
	return readCatalogPlan(tx.QueryContext(t.Context(), prefix+probe.query, probe.args...))
}

var catalogScanPattern = regexp.MustCompile(`(?:Parallel )?Seq Scan on (\w+)`)
var catalogIndexPattern = regexp.MustCompile(`(?:Index(?: Only)? Scan using |Bitmap Index Scan on )([a-zA-Z0-9_]+)`)

func catalogPlanList(re *regexp.Regexp, plan string) string {
	var names []string
	for _, m := range re.FindAllStringSubmatch(plan, -1) {
		names = append(names, m[1])
	}
	slices.Sort(names)
	names = slices.Compact(names)
	if len(names) == 0 {
		return "无"
	}
	return strings.Join(names, "、")
}

func writeCatalogPlan(t *testing.T, report *strings.Builder, db *sql.DB, probe catalogIndexPlan) string {
	t.Helper()
	t.Log(probe.label)
	fmt.Fprintf(report, "\n## %s\n\n", probe.label)
	plan, err := explainCatalogPlan(t, db, probe, true)
	if err != nil {
		if !scaleTimeout(err) {
			t.Errorf("%s：%v", probe.label, err)
			fmt.Fprintf(report, "执行失败：%v。\n", err)
			return ""
		}
		fmt.Fprintln(report, "实际执行超时，以下只记录估算计划。")
		plan, err = explainCatalogPlan(t, db, probe, false)
		if err != nil {
			t.Errorf("%s：%v", probe.label, err)
			fmt.Fprintf(report, "估算失败：%v。\n", err)
			return ""
		}
	}
	fmt.Fprintf(report, "- 顺序扫描节点涉及 %s。\n- 索引节点涉及 %s。\n", catalogPlanList(catalogScanPattern, plan), catalogPlanList(catalogIndexPattern, plan))
	for _, line := range strings.Split(plan, "\n") {
		if strings.HasPrefix(line, "Execution Time: ") || strings.HasPrefix(line, "Planning Time: ") {
			fmt.Fprintf(report, "- %s\n", line)
		}
	}
	fmt.Fprintf(report, "\n<details>\n<summary>执行计划</summary>\n\n```text\n%s\n```\n\n</details>\n", plan)
	return plan
}

func catalogIndexStatements(t *testing.T, f scaleFixture, version int) []catalogIndexPlan {
	t.Helper()
	sqlText := catalogIndexPlans(t, version)
	id := func(kind string, n int) string {
		t.Helper()
		var value string
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), "SELECT scale_id($1,$2)", kind, n).Scan(&value))
		return value
	}
	release, other, track := id("r", 2), id("r", 3), id("t", 2)
	ids := []string{release}
	scope := []any{"scope-2", []string{other}, "new digest", 7}
	deleteArgs, members := []any{scope[0]}, scope[:2]
	listAll := []any{1, 20, true, ""}
	relaxed := []any{"all", 1, 20, release, "zh-CN"}
	protect := []any{[]string{"合成艺人2"}, []string{"合成艺人2"}, ids}
	var aliasArgs []any
	allSQL := sqlText["S7-single"]
	aliasPair := fmt.Sprintf(`[{"bracket_key_id":"%s","alias_key_id":"%s","alias_part":"outer"}]`, id("k", 3), id("k", 2))
	if version == 177 {
		allSQL, listAll = sqlText["S7-all"], listAll[:3]
		aliasArgs = []any{ids}
		var keys []string
		for i := 2; i <= 101; i++ {
			keys = append(keys, fmt.Sprintf("scope-%d", i))
		}
		var batch string
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT jsonb_agg(
			jsonb_build_object('key','scope-'||i,'members',ARRAY[scale_id('r',i+1)],'digest','new digest'))::text
			FROM generate_series(2,101) i`).Scan(&batch))
		scope, deleteArgs, members = []any{batch, 7}, []any{keys}, []any{batch}
		relaxed = []any{"all", 1, 20, "zh-CN", release}
		protect = []any{protect[0], ids, protect[1]}
	}

	return []catalogIndexPlan{
		{"S1 RefreshScan 候选", `SELECT release_id::text,track_id::text,field,layer,source,value,evidence,scan_basis,
			operation_id::text,valid_context FROM catalog_layer_values WHERE release_id=ANY($1::uuid[])
			ORDER BY valid_context->>'written_at' DESC NULLS LAST,source,operation_id`, []any{ids}},
		{"S2 修正计数", sqlText["S2"], nil},
		{"S3 收件箱已处理", sqlText["S3"], []any{StoredRuleVersion, "done", "corrected", 50, 0}},
		{"S4 同目录与同父目录", sqlText["S4"], []any{ids}},
		{"S5 人工归组", sqlText["S5-grouping"], []any{ids}},
		{"S5 扫描署名", sqlText["S5-credits"], []any{ids}},
		{"S6 失效字段", sqlText["S6"], []any{ids}},
		{"S7 单发行修正列表", sqlText["S7-single"], []any{1, 20, true, release}},
		{"S7 全库修正列表", allSQL, listAll},
		{"S8 目录修正值", `SELECT id FROM curation_correction_values WHERE directory_key=$1`, []any{"scope-2"}},
		{"S9 全部重试", sqlText["S9-retry"], []any{"2026-02-02T00:00:00Z"}},
		{"S9 范围删除", sqlText["S9-delete"], deleteArgs},
		{"S9 范围 UPSERT", sqlText["S9-upsert"], scope},
		{"S9 仅更新范围成员", sqlText["S9-members"], members},
		{"S11 署名证据", sqlText["S11"], []any{ids}},
		{"S12 曲目标题", `SELECT title FROM track_effective WHERE id=$1::uuid`, []any{track}},
		{"S12 曲目歌词", `SELECT lyrics FROM track_effective WHERE id=$1::uuid`, []any{track}},
		{"S14 工作状态批量更新 1,000 行", `UPDATE curation_work_states SET status='conflict' WHERE subject='release'
			AND target_id IN (SELECT scale_id('r',i) FROM generate_series(1,1000) i)`, nil},
		{"S15 补写对应名字", sqlText["S15-match-names"], []any{release}},
		{"S15 单发行宽松匹配", sqlText["S15-relaxed"], relaxed},
		{"S15 括号名候选", sqlText["S15-alias"], aliasArgs},
		{"S15 括号别名信号", sqlText["S15-alias-pairs"], []any{ids, aliasPair}},
		{"S15 保护艺名", sqlText["S15-protect"], protect},
		{"S15 艺人事实替换", sqlText["S15-facts"], []any{ids, fmt.Sprintf(
			`[{"release_id":"%s","role":"album_artist","name_id":"%s","position":1,"layer":"scan"}]`, release, id("k", 2))}},
		{"S15 可整理发行", `SELECT id FROM curation_eligible_releases WHERE id=ANY($1::uuid[])`, []any{ids}},
	}
}

type catalogForeignKey struct {
	table, column, parent string
}

func catalogForeignKeys(t *testing.T, db *sql.DB) []catalogForeignKey {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT child.relname,a.attname,parent.relname FROM pg_constraint c
		JOIN pg_class child ON child.oid=c.conrelid JOIN pg_class parent ON parent.oid=c.confrelid
		JOIN pg_attribute a ON (a.attrelid,a.attnum)=(child.oid,c.conkey[1])
		WHERE c.contype='f' AND child.relnamespace=current_schema()::regnamespace AND cardinality(c.conkey)=1
		AND (parent.relname IN ('tracks','operations','external_links') OR parent.relname='releases'
			AND (child.relname,a.attname) IN (('release_groups','default_release_id'),('curation_pending_items','target_id')))
		ORDER BY parent.relname,child.relname,a.attname`)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	var keys []catalogForeignKey
	for rows.Next() {
		var key catalogForeignKey
		requirePendingRefreshOK(t, rows.Scan(&key.table, &key.column, &key.parent))
		keys = append(keys, key)
	}
	requirePendingRefreshOK(t, rows.Err())
	return keys
}

func catalogForeignKeyPlans(t *testing.T, f scaleFixture, report *strings.Builder, version int) {
	t.Helper()
	writeCatalogPlan(t, report, f.db, catalogIndexPlan{"S8/S13 删除 100 首曲目", `WITH removed AS (
		DELETE FROM tracks WHERE id IN (SELECT scale_id('t',i) FROM generate_series(1,100) i) RETURNING id
	) SELECT count(*) FROM removed`, nil})
	source, err := migrations.Files.ReadFile("0156_prune_swept_operations.sql")
	requirePendingRefreshOK(t, err)
	_, function, _ := strings.Cut(string(source), "AS $$")
	prune, _, _ := strings.Cut(function, "$$;")
	const cutoff = "2026-01-01T00:00:00Z"
	var n int
	requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM operations WHERE created_at<=$1::timestamptz`, cutoff).Scan(&n))
	if n != 1000 {
		t.Fatalf("清扫截止时间命中 %d 条操作，预期 1,000 条", n)
	}
	// 直接解释函数体中的清扫语句，使延迟外键的触发器计时可见。
	writeCatalogPlan(t, report, f.db, catalogIndexPlan{"S8/S13 清理 1,000 条操作",
		strings.ReplaceAll(prune, " cutoff", " $1::timestamptz"), []any{cutoff}})
	fmt.Fprintln(report, "\n## 外键引用表探针\n\n按单个主表键执行等值锁定查询。空表或小表上顺序扫描由规划器按成本选择。\n\n| 主表 | 子表与引用列 | 顺序扫描 | 索引 | 执行耗时 |\n|---|---|---|---|---|")
	for _, key := range catalogForeignKeys(t, f.db) {
		var parentID string
		// 在较大的引用表上使用有引用的键。实际删除上方使用单独保留的可删除键。
		requirePendingRefreshOK(t, f.db.QueryRowContext(t.Context(), `SELECT CASE $1::text WHEN 'tracks' THEN scale_id('t',2)
			WHEN 'operations' THEN CASE WHEN $2='withdrawn_by' THEN scale_id('undo',14) ELSE scale_id('model',2) END
			WHEN 'releases' THEN scale_id('r',2) ELSE scale_id('link',2) END`, key.parent, key.column).Scan(&parentID))
		q := fmt.Sprintf("SELECT 1 FROM ONLY %s WHERE %s=$1::uuid FOR KEY SHARE",
			pgx.Identifier{key.table}.Sanitize(), pgx.Identifier{key.column}.Sanitize())
		plan, err := explainCatalogPlan(t, f.db, catalogIndexPlan{key.table + "." + key.column, q, []any{parentID}}, true)
		requirePendingRefreshOK(t, err)
		_, elapsed, _ := strings.Cut(plan, "Execution Time: ")
		fmt.Fprintf(report, "| %s | %s.%s | %s | %s | %s |\n", key.parent, key.table, key.column,
			catalogPlanList(catalogScanPattern, plan), catalogPlanList(catalogIndexPattern, plan), strings.TrimSpace(elapsed))
		if version == 177 {
			expected := map[string]string{
				"curation_correction_values.track_id":     "curation_correction_values_track_id_idx",
				"curation_correction_values.withdrawn_by": "curation_correction_values_withdrawn_by_idx",
				"curation_correction_scopes.operation_id": "curation_correction_scopes_operation_id_idx",
				"play_skips.track_id":                     "play_skips_track_id_idx",
				"play_history.track_id":                   "play_history_track_id_idx",
				"external_links.operation_id":             "external_links_operation_id_idx",
			}[key.table+"."+key.column]
			if expected != "" && !strings.Contains(plan, expected) {
				t.Errorf("%s.%s 缺少索引 %s：\n%s", key.table, key.column, expected, plan)
			}
		}
	}
}

func TestPostgreSQLCatalogIndexesExplain(t *testing.T) {
	if os.Getenv("ROOMUSIC_CURATION_EXPLAIN") != "1" {
		t.Skip("设置 ROOMUSIC_CURATION_EXPLAIN=1 运行规模诊断")
	}
	output := os.Getenv("ROOMUSIC_CATALOG_INDEX_REPORT_DIR")
	if !filepath.IsAbs(output) {
		t.Fatal("ROOMUSIC_CATALOG_INDEX_REPORT_DIR 需要绝对路径")
	}
	db, err := postgres.Open(t.Context(), postgrestest.NewSchema(t, "catalog_indexes_"))
	requirePendingRefreshOK(t, err)
	defer db.Close()
	db.SetMaxOpenConns(1)
	f := seedCurationScale(t, db)
	fixture := f.seedCatalogIndexData(t)
	t.Log(fixture)
	f.exec(t, "SET statement_timeout='90s'")
	baselineIndexes := map[string]int64{}
	for _, version := range []int{176, 177} {
		t.Run(fmt.Sprintf("%04d", version), func(t *testing.T) {
			suffix, filename := ".down", "before.md"
			if version == 177 {
				suffix, filename = "", "after.md"
			}
			migrationStart := time.Now()
			applyCatalogIndexesSQL(t, db, suffix)
			migrationElapsed := time.Since(migrationStart)
			indexes := catalogIndexSizes(t, db)
			postgrestest.AnalyzeSchema(t, t.Context(), db)
			var report strings.Builder
			t.Cleanup(func() {
				if err := os.WriteFile(filepath.Join(output, filename), []byte(report.String()), 0644); err != nil {
					t.Error(err)
				}
			})
			var env string
			requirePendingRefreshOK(t, db.QueryRowContext(t.Context(), `SELECT current_setting('server_version')||
				'，jit='||current_setting('jit')||'，work_mem='||current_setting('work_mem')`).Scan(&env))
			fmt.Fprintf(&report, "# %04d 执行计划\n\n%s\n\n%s。用同一个合成 schema 执行 0177 的 down 和 up，分别 ANALYZE。业务 SQL 快照取自 ea7b300d 和 5220d007。写入计划逐条回滚，未清缓存。S9 范围投影在 0176 每次一个键，在 0177 每次 100 个键。S9 全部重试使用各版本相同的范围和状态。常规计划限时 90 秒，批量刷新与批量删除限时 6 分钟。\n", version, fixture, env)
			if version == 176 {
				baselineIndexes = indexes
			} else {
				var added int
				var bytes int64
				for name, size := range indexes {
					if _, found := baselineIndexes[name]; !found {
						added++
						bytes += size
					}
				}
				fmt.Fprintf(&report, "\n0177 升级用时 %s，同一夹具新增 %d 个索引，占用 %.2f MiB。\n", migrationElapsed.Round(time.Millisecond), added, float64(bytes)/(1<<20))
			}
			for _, probe := range catalogIndexStatements(t, f, version) {
				plan := writeCatalogPlan(t, &report, db, probe)
				if version == 177 && strings.HasPrefix(probe.label, "S1 ") && strings.Contains(plan, "Seq Scan on curation_correction_values") {
					t.Error("单发行 RefreshScan 仍顺序扫描 curation_correction_values")
				}
				if version == 177 && strings.HasPrefix(probe.label, "S12 曲目标题") &&
					(!strings.Contains(plan, "catalog_field_layers_track_short_display") || strings.Contains(plan, "SubPlan")) {
					t.Error("只读标题仍未使用短字段索引或触发了子计划")
				}
			}
			catalogForeignKeyPlans(t, f, &report, version)
		})
	}
}

func catalogIndexSizes(t *testing.T, db *sql.DB) map[string]int64 {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT relname,pg_relation_size(oid) FROM pg_class
		WHERE relnamespace=current_schema()::regnamespace AND relkind='i'`)
	requirePendingRefreshOK(t, err)
	defer rows.Close()
	result := make(map[string]int64)
	for rows.Next() {
		var name string
		var size int64
		requirePendingRefreshOK(t, rows.Scan(&name, &size))
		result[name] = size
	}
	requirePendingRefreshOK(t, rows.Err())
	return result
}
