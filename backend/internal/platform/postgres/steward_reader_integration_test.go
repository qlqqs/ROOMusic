package postgres

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/qlqq/roomusic/backend/internal/platform/postgres/postgrestest"
)

func TestPostgreSQLStewardReader(t *testing.T) {
	ctx := t.Context()
	databaseURL := postgrestest.NewSchema(t, "steward_reader_")
	app := openMigrationTestDatabaseURL(t, databaseURL)
	t.Cleanup(func() { _ = app.Close() })
	if err := applyMigrations(ctx, app); err != nil {
		t.Fatal(err)
	}
	rollbackExec(t, app, "CREATE TABLE steward_write_fixture (value integer)")
	rollbackExec(t, app, "INSERT INTO steward_write_fixture VALUES (17)")
	reader, role := openStewardTestReader(t, app, databaseURL)
	appRole := stewardCurrentUser(t, app)
	if role == appRole || !strings.HasPrefix(role, "roomusic_read_") {
		t.Fatalf("期望独立诊断账号，得到 %q，应用账号 %q", role, appRole)
	}

	t.Run("列名登记", func(t *testing.T) { checkStewardColumnInventory(t, app) })
	t.Run("屏蔽视图", func(t *testing.T) { checkStewardMaskedViews(t, app) })
	t.Run("目录权限", func(t *testing.T) { checkStewardCatalogPermissions(t, app, role) })
	t.Run("写入检查", func(t *testing.T) { checkStewardWritesDenied(t, reader) })
	t.Run("连接身份", func(t *testing.T) { checkStewardIdentity(t, reader, role, appRole) })
	t.Run("重复同步与隔离", func(t *testing.T) {
		rollbackExec(t, app, "CREATE TABLE steward_sync_fixture (value integer)")
		rollbackExec(t, app, "INSERT INTO steward_sync_fixture VALUES (42)")
		var value int
		err := reader.QueryRowContext(t.Context(), "SELECT value FROM steward_sync_fixture").Scan(&value)
		assertStewardSQLState(t, err, "42501")

		next, err := OpenStewardReadOnly(t.Context(), app, databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = next.Close() })
		if got := stewardCurrentUser(t, next); got != role {
			t.Errorf("相同 schema 的账号变为 %q，期望 %q", got, role)
		}
		if err := next.QueryRowContext(t.Context(), "SELECT value FROM steward_sync_fixture").Scan(&value); err != nil || value != 42 {
			t.Errorf("同步后查询新表得到 %d，错误 %v，期望 42", value, err)
		}

		otherURL := postgrestest.NewSchema(t, "steward_reader_other_")
		other := openMigrationTestDatabaseURL(t, otherURL)
		t.Cleanup(func() { _ = other.Close() })
		rollbackExec(t, other, "CREATE TABLE steward_sync_fixture (value integer)")
		rollbackExec(t, other, "INSERT INTO steward_sync_fixture VALUES (84)")
		otherReader, otherRole := openStewardTestReader(t, other, otherURL)
		if otherRole == role {
			t.Errorf("不同 schema 共用账号 %q", role)
		}
		if err := otherReader.QueryRowContext(t.Context(), "SELECT value FROM steward_sync_fixture").Scan(&value); err != nil || value != 84 {
			t.Errorf("第二个 schema 查询得到 %d，错误 %v，期望 84", value, err)
		}
		var schema string
		if err := app.QueryRowContext(t.Context(), "SELECT current_schema()").Scan(&schema); err != nil {
			t.Fatal(err)
		}
		err = otherReader.QueryRowContext(t.Context(), "SELECT value FROM "+pgx.Identifier{schema, "steward_sync_fixture"}.Sanitize()).Scan(&value)
		assertStewardSQLState(t, err, "42501")
	})
	t.Run("密码含未转义的 @", func(t *testing.T) {
		parsed, err := url.Parse(databaseURL)
		if err != nil {
			t.Fatal("无效的集成测试连接 URL")
		}
		address := strings.Replace(databaseURL, parsed.User.String()+"@", parsed.User.Username()+":p@ss@", 1)
		pool, err := OpenStewardReadOnly(t.Context(), app, address)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = pool.Close() })
		if got := stewardCurrentUser(t, pool); got != role {
			t.Errorf("诊断账号 = %q，期望 %q", got, role)
		}
	})
	t.Run("同步日志和错误", func(t *testing.T) { checkStewardPasswordRedaction(t, app, databaseURL) })
}

func openStewardTestReader(t *testing.T, app *sql.DB, databaseURL string) (*sql.DB, string) {
	t.Helper()
	reader, err := OpenStewardReadOnly(t.Context(), app, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	role := stewardCurrentUser(t, reader)
	t.Cleanup(func() {
		_ = reader.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		name := pgx.Identifier{role}.Sanitize()
		if _, err := app.ExecContext(ctx, "DROP OWNED BY "+name); err != nil {
			t.Errorf("撤销测试账号授权：%v", err)
		}
		if _, err := app.ExecContext(ctx, "DROP ROLE "+name); err != nil {
			t.Errorf("清理测试账号：%v", err)
		}
	})
	return reader, role
}

type stewardRowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func stewardCurrentUser(t *testing.T, conn stewardRowQuerier) string {
	t.Helper()
	var user string
	if err := conn.QueryRowContext(t.Context(), "SELECT current_user").Scan(&user); err != nil {
		t.Fatal(err)
	}
	return user
}

func assertStewardSQLState(t *testing.T, err error, expected ...string) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || !slices.Contains(expected, pgErr.SQLState()) {
		t.Errorf("收到错误 %v，期望 SQLSTATE %v", err, expected)
	}
}

func checkStewardColumnInventory(t *testing.T, app *sql.DB) {
	t.Helper()
	pattern := regexp.MustCompile(`(?i)password|secret|token|cipher|sealed|credential|_key$|hash`)
	rows, err := app.QueryContext(t.Context(), `
		SELECT c.table_name, c.column_name, t.table_type
		FROM information_schema.columns c
		JOIN information_schema.tables t USING (table_catalog, table_schema, table_name)
		WHERE c.table_schema = current_schema() AND t.table_type IN ('BASE TABLE', 'VIEW')
		ORDER BY c.table_name, c.ordinal_position`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := make(map[string]bool)
	for rows.Next() {
		var table, column, relationType string
		if err := rows.Scan(&table, &column, &relationType); err != nil {
			t.Fatal(err)
		}
		fullName := table + "." + column
		masked := slices.Contains(maskedColumns[table], column)
		reason, allowed := stewardReaderAllowedColumns[fullName]
		if pattern.MatchString(column) {
			seen[fullName] = true
			if relationType == "BASE TABLE" && masked == allowed {
				t.Errorf("%s 必须恰好登记一次，屏蔽=%t，放行=%t", fullName, masked, allowed)
			}
		}
		if allowed && strings.TrimSpace(reason) == "" {
			t.Errorf("%s 缺少放行理由", fullName)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for column := range stewardReaderAllowedColumns {
		if !seen[column] {
			t.Errorf("放行项 %s 已无对应的凭据样式列", column)
		}
	}
}

func checkStewardMaskedViews(t *testing.T, app *sql.DB) {
	t.Helper()
	for table, hidden := range maskedColumns {
		t.Run(table, func(t *testing.T) {
			view := table + "_masked"
			var exists bool
			err := app.QueryRowContext(t.Context(), `SELECT EXISTS (
				SELECT FROM information_schema.views WHERE table_schema = current_schema() AND table_name = $1
			)`, view).Scan(&exists)
			if err != nil || !exists {
				t.Fatalf("期望存在视图 %s，错误 %v", view, err)
			}
			want := stewardRelationColumns(t, app, table)
			for _, column := range hidden {
				if _, ok := want[column]; !ok {
					t.Errorf("屏蔽清单中的基础列 %s.%s 不存在", table, column)
				}
				delete(want, column)
				want[column+"_present"] = "boolean"
			}
			got := stewardRelationColumns(t, app, view)
			for column, kind := range want {
				if got[column] != kind {
					t.Errorf("%s.%s 类型为 %q，期望 %q", view, column, got[column], kind)
				}
			}
			for column := range got {
				if _, ok := want[column]; !ok {
					t.Errorf("%s 包含额外列 %s", view, column)
				}
			}
		})
	}
}

func stewardRelationColumns(t *testing.T, app *sql.DB, relation string) map[string]string {
	t.Helper()
	rows, err := app.QueryContext(t.Context(), `
		SELECT column_name, udt_name FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1`, relation)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns := make(map[string]string)
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			t.Fatal(err)
		}
		if kind == "bool" {
			kind = "boolean"
		}
		columns[name] = kind
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return columns
}

func checkStewardCatalogPermissions(t *testing.T, app *sql.DB, role string) {
	t.Helper()
	ctx := t.Context()
	for table := range maskedColumns {
		var tableGrant, columnGrant, viewGrant bool
		err := app.QueryRowContext(ctx, `SELECT
			has_table_privilege($1::name, format('%I.%I', current_schema(), $2::text),
				'SELECT, INSERT, UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER, MAINTAIN'),
			has_any_column_privilege($1::name, format('%I.%I', current_schema(), $2::text), 'SELECT, INSERT, UPDATE, REFERENCES'),
			has_table_privilege($1::name, format('%I.%I', current_schema(), $2::text || '_masked'), 'SELECT')`,
			role, table).Scan(&tableGrant, &columnGrant, &viewGrant)
		if err != nil {
			t.Errorf("检查 %s 权限：%v", table, err)
			continue
		}
		if tableGrant || columnGrant || !viewGrant {
			t.Errorf("%s 权限：基础表=%t，基础列=%t，屏蔽视图可读=%t", table, tableGrant, columnGrant, viewGrant)
		}
	}

	rows, err := app.QueryContext(ctx, `
		SELECT DISTINCT v.relname, r.relname, a.attname
		FROM pg_rewrite w
		JOIN pg_class v ON v.oid = w.ev_class
		JOIN pg_depend d ON d.classid = 'pg_rewrite'::regclass AND d.objid = w.oid
		JOIN pg_class r ON d.refclassid = 'pg_class'::regclass AND r.oid = d.refobjid
		JOIN pg_attribute a ON a.attrelid = r.oid AND (a.attnum = d.refobjsubid OR d.refobjsubid = 0)
		WHERE v.relnamespace = current_schema()::regnamespace AND v.relkind IN ('v','m')
		  AND r.relnamespace = v.relnamespace AND r.relkind IN ('r','p','f')
		  AND a.attnum > 0 AND NOT a.attisdropped
		  AND has_schema_privilege($1::name, v.relnamespace, 'USAGE')
		  AND (has_table_privilege($1::name, v.oid, 'SELECT') OR has_any_column_privilege($1::name, v.oid, 'SELECT'))
		ORDER BY 1, 2, 3`, role)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var view, table, column string
		if err := rows.Scan(&view, &table, &column); err != nil {
			t.Fatal(err)
		}
		base, maskedView := strings.CutSuffix(view, "_masked")
		if maskedView && len(maskedColumns[base]) > 0 {
			continue
		}
		if slices.Contains(maskedColumns[table], column) {
			t.Errorf("可读视图 %s 引用了屏蔽列 %s.%s", view, table, column)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var definers string
	err = app.QueryRowContext(ctx, `
		SELECT COALESCE(string_agg(proname::text, ', ' ORDER BY proname), '')
		FROM pg_proc WHERE pronamespace = current_schema()::regnamespace AND prosecdef`).Scan(&definers)
	if err != nil || definers != "" {
		t.Errorf("应用 schema 的 SECURITY DEFINER 对象为 %q，错误 %v", definers, err)
	}
}

func checkStewardWritesDenied(t *testing.T, reader *sql.DB) {
	t.Helper()
	var value int
	if err := reader.QueryRowContext(t.Context(), "SELECT value FROM steward_write_fixture").Scan(&value); err != nil || value != 17 {
		t.Fatalf("写入夹具应可读，得到 %d，错误 %v", value, err)
	}
	for _, tc := range []struct{ name, statement string }{
		{"insert", "INSERT INTO steward_write_fixture VALUES (18)"},
		{"update", "UPDATE steward_write_fixture SET value = 18"},
		{"delete", "DELETE FROM steward_write_fixture"},
		{"create_table", "CREATE TABLE steward_write_forbidden (value integer)"},
		{"create_temp_table", "CREATE TEMP TABLE steward_write_forbidden (value integer)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			_, err := reader.ExecContext(ctx, tc.statement)
			t.Run("默认只读", func(t *testing.T) {
				assertStewardSQLState(t, err, "25006", "42501")
			})

			t.Run("显式读写", func(t *testing.T) {
				ctx := t.Context()
				tx, err := reader.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				if _, err := tx.ExecContext(ctx, "SET TRANSACTION READ WRITE"); err != nil {
					assertStewardSQLState(t, err, "25006", "42501")
					return
				}
				_, err = tx.ExecContext(ctx, tc.statement)
				assertStewardSQLState(t, err, "42501", "25006")
			})
		})
	}
}

func checkStewardIdentity(t *testing.T, reader *sql.DB, role, appRole string) {
	t.Helper()
	quotedRole := pgx.Identifier{appRole}.Sanitize()
	for _, tc := range []struct {
		name, statement string
		args            []any
	}{
		{name: "reset_role", statement: "RESET ROLE"},
		{name: "set_config", statement: "SELECT set_config('role', $1, false)", args: []any{appRole}},
		{name: "set_role", statement: "SET ROLE " + quotedRole},
		{name: "session_authorization", statement: "SET SESSION AUTHORIZATION " + quotedRole},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			conn, err := reader.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if user := stewardCurrentUser(t, conn); user != role {
				t.Fatalf("命令前 current_user=%q，期望 %q", user, role)
			}
			_, err = conn.ExecContext(ctx, tc.statement, tc.args...)
			if tc.name == "reset_role" {
				if err != nil {
					t.Errorf("RESET ROLE 失败：%v", err)
				}
			} else {
				assertStewardSQLState(t, err, "42501")
			}
			if user := stewardCurrentUser(t, conn); user != role {
				t.Errorf("命令后 current_user=%q，期望 %q", user, role)
			}
			_, err = conn.ExecContext(ctx, "SELECT password_hash FROM users")
			assertStewardSQLState(t, err, "42501")
		})
	}
}

func checkStewardPasswordRedaction(t *testing.T, app *sql.DB, databaseURL string) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	previous := slog.Default()
	slog.SetDefault(logger)
	t.Cleanup(func() { slog.SetDefault(previous) })

	ctx := t.Context()
	pool, err := OpenStewardReadOnly(ctx, app, databaseURL)
	if err != nil {
		t.Fatal("用于捕获测试密码的同步失败")
	}
	defer pool.Close()
	conn, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal("无法取得只读测试连接")
	}
	var password string
	err = conn.Raw(func(driver any) error {
		password = driver.(*stdlib.Conn).Conn().Config().Password
		return nil
	})
	_ = conn.Close()
	if err != nil || password == "" {
		t.Fatal("未取得只读测试连接的密码")
	}

	unavailable := unavailableStewardURL(t, databaseURL)
	failedPool, err := OpenStewardReadOnly(ctx, app, unavailable)
	if failedPool != nil {
		failedPool.Close()
	}
	if err == nil {
		t.Fatal("不可连接的地址未触发同步后的连接失败")
	}
	// 启动入口会将返回错误作为 WARN 记录。
	logger.Warn("管家只读数据库不可用", "reason", err.Error())
	rotatedPassword := regexp.MustCompile(`(?i)([a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}){2}`)
	if strings.Contains(err.Error(), password) || rotatedPassword.MatchString(err.Error()) {
		t.Error("同步错误包含只读账号密码")
	}
	if strings.Contains(logs.String(), password) || rotatedPassword.MatchString(logs.String()) {
		t.Error("同步日志包含只读账号密码")
	}
	if err.Error() != "诊断账号无法连接" {
		t.Error("未到达密码轮换后的连接失败分支")
	}
}

func unavailableStewardURL(t *testing.T, databaseURL string) string {
	t.Helper()
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal("无效的集成测试连接 URL")
	}
	query := parsed.Query()
	query.Set("host", t.TempDir())
	parsed.RawQuery = query.Encode()
	return parsed.String()
}

// 每个例外只放行具体列。curation_review_values 是视图，沿用迁移报告中的放行理由。
var stewardReaderAllowedColumns = map[string]string{
	"local_scope_keys.scope_key":                 "本地整理使用的目录内专辑或艺人分组标识",
	"artist_external_artworks.storage_key":       "封面在实例文件存储中的资源标识",
	"artist_manual_aliases.name_hash":            "艺人名字归一化、拼写、别名或巡检匹配标识",
	"artist_manual_artworks.storage_key":         "封面在实例文件存储中的资源标识",
	"artist_name_keys.key_hash":                  "艺人名字归一化、拼写、别名或巡检匹配标识",
	"artist_name_keys.normalized_key":            "艺人名字归一化、拼写、别名或巡检匹配标识",
	"artist_names.spelling_hash":                 "艺人名字归一化、拼写、别名或巡检匹配标识",
	"artist_profiles.list_sort_key":              "展示或歌单条目的排序值",
	"artist_profiles.sort_key":                   "展示或歌单条目的排序值",
	"artist_tag_evidence.tag_key":                "资料字段名或标签名",
	"artwork_retained.storage_key":               "封面在实例文件存储中的资源标识",
	"catalog_projection_state.manifest_sealed":   "目录投影清单是否封存的布尔状态",
	"curation_correction_scopes.directory_key":   "整理目录或归组范围标识",
	"curation_correction_values.directory_key":   "整理目录或归组范围标识",
	"curation_match_revert_receipts.request_key": "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"curation_model_exceptions.suggestion_key":   "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"curation_model_state.config_key":            "模型配置状态摘要，输入包括密文的摘要计算，仅用于判断配置有无变化",
	"curation_model_state.model_key":             "模型端点、协议和模型名的组合摘要",
	"curation_model_state.streak_key":            "整理连续失败的分类标识",
	"curation_model_usage.cache_write_tokens":    "模型用量计数",
	"curation_model_usage.cached_input_tokens":   "模型用量计数",
	"curation_model_usage.input_tokens":          "模型用量计数",
	"curation_model_usage.output_tokens":         "模型用量计数",
	"curation_patrol_names.latin_key":            "艺人名字归一化、拼写、别名或巡检匹配标识",
	"curation_patrol_names.original_key":         "艺人名字归一化、拼写、别名或巡检匹配标识",
	"curation_pending_items.local_directory_key": "本地整理目录标识",
	"curation_pending_items.item_tokens":         "模型用量计数",
	"curation_recheck_receipts.request_key":      "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"curation_redo_runs.request_key":             "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"tag_writeback_runs.request_key":             "标签写入和恢复的幂等去重标识，授权另由用户身份检查",
	"curation_review_values.directory_key":       "整理目录或归组范围标识",
	"curation_settings.max_request_tokens":       "模型请求上限或每日预算",
	"curation_settings.max_output_tokens":        "模型请求上限或每日预算",
	"curation_settings.model_daily_token_limit":  "模型请求上限或每日预算",
	"curation_suppressions.value_hash":           "整理中已屏蔽资料值的匹配摘要",
	"library_root_operations.idempotency_key":    "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"local_model_groupings.directory_key":        "整理目录或归组范围标识",
	"manual_artwork_resources.storage_key":       "封面在实例文件存储中的资源标识",
	"operations.idempotency_key":                 "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"personal_playlist_items.order_key":          "展示或歌单条目的排序值",
	"personal_playlist_requests.idempotency_key": "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"personal_playlist_requests.request_hash":    "歌单操作内容的幂等摘要",
	"personal_playlist_undo.order_key":           "展示或歌单条目的排序值",
	"personal_playlist_undo.restore_request_key": "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"personal_playlist_undo.token":               "歌单单次撤销记录的 UUID，读取和恢复均绑定成员及歌单",
	"play_history.idempotency_key":               "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"release_artworks.content_hash":              "封面或歌词内容去重和完整性校验",
	"release_artworks.storage_key":               "封面在实例文件存储中的资源标识",
	"release_external_artworks.content_hash":     "封面或歌词内容去重和完整性校验",
	"release_external_artworks.storage_key":      "封面在实例文件存储中的资源标识",
	"release_field_decisions.field_key":          "资料字段名或标签名",
	"scan_candidate_states.candidate_key":        "扫描候选匹配标识",
	"scan_observations.candidate_key":            "扫描候选匹配标识",
	"scrobble_receipts.request_key":              "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"sonos_device_aliases.airplay_key":           "Sonos 设备关联的局域网 AirPlay 接收端标识",
	"sonos_device_aliases.sonos_key":             "局域网 Sonos 设备标识",
	"sonos_device_aliases.upnp_key":              "Sonos 设备关联的局域网 UPnP 渲染器标识",
	"source_plugins.manifest_hash":               "插件清单与程序的完整性校验",
	"source_plugins.wasm_hash":                   "插件清单与程序的完整性校验",
	"steward_access_tokens.token_tail":           "管理界面显示的访问令牌末四位",
	"steward_messages.cache_write_tokens":        "模型用量计数",
	"steward_messages.cached_input_tokens":       "模型用量计数",
	"steward_messages.input_tokens":              "模型用量计数",
	"steward_messages.output_tokens":             "模型用量计数",
	"steward_messages.reasoning_tokens":          "模型用量计数",
	"steward_plan_items.idempotency_key":         "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"steward_tool_calls.idempotency_key":         "操作重放、建议关联或幂等去重标识，授权另由用户身份检查",
	"track_external_lyrics.content_hash":         "封面或歌词内容去重和完整性校验",
	"upload_batches.token_id":                    "上传令牌记录的 UUID 外键，不含令牌值",
	"upload_batches.token_name":                  "创建上传批次时的令牌名称快照，不含令牌值",
	"upload_files.hash_state":                    "分块上传的文件散列进度",
}

func TestPostgreSQLApplicationAndStewardReaderJIT(t *testing.T) {
	ctx := t.Context()
	url := postgrestest.NewSchema(t, "jit_pools_")
	app, err := Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	if err := applyMigrations(ctx, app); err != nil {
		t.Fatal(err)
	}
	reader, _ := openStewardTestReader(t, app, url)
	for name, pool := range map[string]*sql.DB{"应用": app, "管家只读": reader} {
		t.Run(name, func(t *testing.T) {
			var jit string
			if err := pool.QueryRowContext(t.Context(), "SHOW jit").Scan(&jit); err != nil {
				t.Fatal(err)
			}
			if jit != "off" {
				t.Errorf("SHOW jit=%s，期望 off", jit)
			}
		})
	}
}
