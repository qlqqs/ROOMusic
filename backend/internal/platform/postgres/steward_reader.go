package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

var maskedColumns = map[string][]string{
	"users":                    {"password_hash"},
	"sessions":                 {"token_hash"},
	"steward_access_tokens":    {"token_hash"},
	"steward_user_settings":    {"key_ciphertext", "search_key_ciphertext"},
	"curation_source_keys":     {"ciphertext"},
	"subsonic_api_keys":        {"digest", "ciphertext"},
	"subsonic_credentials":     {"sealed"},
	"airplay_pairings":         {"credentials_ciphertext"},
	"scrobble_accounts":        {"credential"},
	"scrobble_lastfm_settings": {"custom_key", "custom_secret"},
	"scrobble_receipts":        {"signature"},
	"outbound_proxy_settings":  {"password_ciphertext"},
	"steward_messages":         {"content", "context", "provider_blocks"},
	"steward_conversations":    {"title", "summary"},
	"steward_memories":         {"content"},
	"steward_tool_calls":       {"input", "output"},
	"steward_plan_items":       {"input", "preview", "result"},
	"steward_reviews":          {"items"},
}

// OpenStewardReadOnly 在迁移提交后重建本实例诊断账号的授权。
func OpenStewardReadOnly(ctx context.Context, app *sql.DB, databaseURL string) (*sql.DB, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("无法读取诊断连接配置")
	}
	tx, err := app.BeginTx(ctx, nil)
	if err != nil {
		return nil, errors.New("无法开始诊断账号同步")
	}
	defer tx.Rollback()
	var database, schema, searchPath string
	if err := tx.QueryRowContext(ctx, "SELECT current_database(), current_schema(), current_setting('search_path')").Scan(&database, &schema, &searchPath); err != nil {
		return nil, errors.New("无法读取诊断数据库位置")
	}
	digest := sha256.Sum256([]byte(database + "\x00" + schema))
	role := fmt.Sprintf("roomusic_read_%x", digest[:10])
	namespace := pgx.Identifier{schema}.Sanitize()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", role); err != nil {
		return nil, errors.New("无法锁定诊断账号同步")
	}
	// 角色名仅含固定前缀及十六进制。密码在服务端生成；活动语句与错误上下文不含密码。
	_, err = tx.ExecContext(ctx, `DO $sync$
	DECLARE secret text := gen_random_uuid()::text || gen_random_uuid()::text;
	BEGIN
	  BEGIN CREATE ROLE `+role+`; EXCEPTION WHEN duplicate_object THEN NULL; END;
	  BEGIN
	    EXECUTE format('ALTER ROLE `+role+` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT CONNECTION LIMIT 2 PASSWORD %L', secret);
	  EXCEPTION WHEN OTHERS THEN RAISE EXCEPTION 'diagnostic role rotation failed'; END;
	  PERFORM set_config('roomusic.reader_password', secret, true);
	END $sync$`)
	if err != nil {
		return nil, errors.New("无法同步诊断账号")
	}
	var password string
	if err := tx.QueryRowContext(ctx, "SELECT current_setting('roomusic.reader_password')").Scan(&password); err != nil {
		return nil, errors.New("无法配置诊断连接")
	}
	for _, stmt := range []string{
		"ALTER ROLE " + role + " SET default_transaction_read_only = on",
		"ALTER ROLE " + role + " SET statement_timeout = '5s'",
		"ALTER ROLE " + role + " SET idle_in_transaction_session_timeout = '10s'",
		"GRANT pg_read_all_stats TO " + role + " WITH INHERIT TRUE, SET FALSE",
		"REVOKE TEMPORARY ON DATABASE " + pgx.Identifier{database}.Sanitize() + " FROM PUBLIC, " + role,
		"REVOKE ALL ON SCHEMA " + namespace + " FROM " + role,
		"GRANT USAGE ON SCHEMA " + namespace + " TO " + role,
		"REVOKE ALL ON ALL TABLES IN SCHEMA " + namespace + " FROM " + role,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return nil, errors.New("无法同步诊断权限")
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT relname FROM pg_class WHERE relnamespace=$1::regnamespace AND relkind IN ('r','p','v','m','f') ORDER BY relname`, namespace)
	if err != nil {
		return nil, errors.New("无法读取诊断表清单")
	}
	var relations []string
	for rows.Next() {
		var table string
		if err := rows.Scan(&table); err != nil {
			rows.Close()
			return nil, errors.New("无法读取诊断表名")
		}
		if _, masked := maskedColumns[table]; !masked {
			relations = append(relations, pgx.Identifier{schema, table}.Sanitize())
		}
	}
	if err := rows.Err(); err != nil {
		return nil, errors.New("无法读取诊断表清单")
	}
	if _, err := tx.ExecContext(ctx, "GRANT SELECT ON "+strings.Join(relations, ", ")+" TO "+role); err != nil {
		return nil, errors.New("无法授权诊断查询")
	}
	if err := tx.Commit(); err != nil {
		return nil, errors.New("无法提交诊断权限")
	}
	cfg.Database, cfg.User, cfg.Password = database, role, password
	cfg.RuntimeParams = map[string]string{"search_path": searchPath, "application_name": "roomusic_steward_reader", "jit": "off"}
	cfg.DefaultQueryExecMode = pgx.QueryExecModeDescribeExec
	pool := stdlib.OpenDB(*cfg)
	pool.SetMaxOpenConns(2)
	// 一次调用独占一个会话，用完断开，释放会话锁和设置。
	pool.SetMaxIdleConns(0)
	if err := pool.PingContext(ctx); err != nil {
		pool.Close()
		return nil, errors.New("诊断账号无法连接")
	}
	return pool, nil
}
