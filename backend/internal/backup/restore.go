package backup

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
)

type MigrationSummary struct {
	Version int64 `json:"version"`
	Rows    int64 `json:"rows"`
}
type RestorePreview struct {
	Name              string
	CreatedAt         time.Time
	SizeBytes         int64
	BackupMigrations  MigrationSummary
	CurrentMigrations MigrationSummary
	Database          string
	NewerVersion      bool
}
type TableCount struct {
	Name    string
	Rows    int64
	Missing bool
}
type RestoreResult struct {
	SafetyBackup string
	Migrations   MigrationSummary
	Tables       []TableCount
}

// RestoreError 的 SafetyBackup 非空表示已经进入重建阶段，必须提示恢复命令。
type RestoreError struct {
	Reason       string
	Connections  int
	SafetyBackup string
}

func (e *RestoreError) Error() string {
	switch e.Reason {
	case "state_write":
		return "数据库已恢复，无法写入恢复状态。请检查备份目录权限。"
	case "invalid_backup":
		return "这不是可用的备份文件。"
	case "permission":
		return "数据库用户没有重建数据库的权限，不能恢复。"
	case "connections":
		return fmt.Sprintf("还有 %d 个连接在使用数据库，请先停止 ROOMusic", e.Connections)
	case "safety_backup":
		return "恢复前的备份没有成功，数据库没有改动。"
	case "rebuild", "restore", "verify":
		return "恢复没有成功，数据库现在可能是空的。"
	default:
		return "无法准备数据库恢复。"
	}
}

// RestoreSession 持有已校验文件的句柄，确认期间文件被清理或替换也不会改变恢复输入。
// 调用方必须 Close；恢复操作不可重复执行。
type RestoreSession struct {
	Preview        RestorePreview
	service        *Service
	file           *os.File
	db             *sql.DB
	username       string
	used           bool
	recoverySafety string
	partialImport  bool // 导入中途失败，目标库里可能留有部分数据。
}

func (r *RestoreSession) RecoveringBlocked() bool { return r.recoverySafety != "" }

func (r *RestoreSession) Close() {
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
	if r.db != nil {
		_ = r.db.Close()
		r.db = nil
	}
}

func (s *Service) PrepareRestore(ctx context.Context, input string) (*RestoreSession, error) {
	path := input
	if !strings.Contains(input, "/") {
		path = filepath.Join(s.settings.Directory, input)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, &RestoreError{Reason: "invalid_backup"}
	}
	session := &RestoreSession{service: s, file: file}
	if err := session.inspect(ctx, filepath.Base(input), false); err != nil {
		session.Close()
		return nil, err
	}
	state, err := s.readRestoreState()
	if err == nil {
		if state != nil && state.Phase == "blocked" {
			session.recoverySafety = *state.SafetyBackup
			err = session.prepareRecovery(ctx, false)
		} else {
			err = session.prepareDatabase(ctx, false)
		}
	}
	if err != nil {
		session.Close()
		return nil, err
	}
	return session, nil
}

func (r *RestoreSession) prepareDatabase(ctx context.Context, wait bool) error {
	address, err := restoreURL(r.service.settings.DatabaseURL, "")
	if err != nil {
		return err
	}
	r.db, err = connectRestoreDatabase(ctx, address, wait)
	if err != nil {
		return &RestoreError{Reason: "connect"}
	}
	// 本会话的安全备份与连接计数串行，不能把自己留在池里的连接算成外部连接。
	r.db.SetMaxIdleConns(0)
	database, user, permitted, err := restorePermission(ctx, r.db)
	if err != nil {
		return err
	}
	if !permitted {
		return &RestoreError{Reason: "permission"}
	}
	r.Preview.Database = database
	r.username = user
	if err = waitConnections(ctx, wait, r.checkConnections); err != nil {
		return err
	}
	r.Preview.CurrentMigrations, err = databaseMigrations(ctx, r.db)
	if err != nil {
		return &RestoreError{Reason: "connect"}
	}
	return nil
}

// 已有安全备份时从维护库取得身份，覆盖 DROP 成功、CREATE 尚未完成的情况。
func (r *RestoreSession) prepareRecovery(ctx context.Context, wait bool) error {
	target, err := pgx.ParseConfig(r.service.settings.DatabaseURL)
	if err != nil || !restorableDatabase(target.Database) {
		return &RestoreError{Reason: "permission"}
	}
	r.Preview.Database = target.Database
	address, err := restoreURL(r.service.settings.DatabaseURL, "postgres")
	if err != nil {
		return err
	}
	db, err := connectRestoreDatabase(ctx, address, wait)
	if err != nil {
		return &RestoreError{Reason: "connect"}
	}
	defer db.Close()
	var permitted bool
	if err = db.QueryRowContext(ctx, "SELECT current_user, rolsuper OR rolcreatedb FROM pg_roles WHERE rolname=current_user").Scan(&r.username, &permitted); err != nil {
		return &RestoreError{Reason: "connect"}
	}
	if !permitted {
		return &RestoreError{Reason: "permission"}
	}
	return waitConnections(ctx, wait, func(ctx context.Context) error {
		return connectionCount(db.QueryRowContext(ctx, "SELECT count(*) FROM pg_stat_activity WHERE datname=$1 AND backend_type='client backend'", target.Database))
	})
}

// 容器入口等数据库接受连接；进程内重启跳过容器入口，因此也要等待。
func connectRestoreDatabase(ctx context.Context, address string, wait bool) (*sql.DB, error) {
	if !wait {
		return postgres.Connect(ctx, address)
	}
	for {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		db, err := postgres.Connect(probe, address)
		cancel()
		if err == nil {
			return db, nil
		}
		// 服务端已响应且明确拒绝权限或目标库时，按当前恢复阶段记录失败。
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && (pgErr.Code == "42501" || pgErr.Code == "3D000" || strings.HasPrefix(pgErr.Code, "28")) {
			return nil, &RestoreError{Reason: "connect"}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

func restorableDatabase(name string) bool {
	return name != "" && name != "postgres" && name != "template0" && name != "template1"
}

func restorePermission(ctx context.Context, db *sql.DB) (string, string, bool, error) {
	var database, user string
	var permitted bool
	err := db.QueryRowContext(ctx, `SELECT current_database(), current_user, r.rolsuper OR (r.rolcreatedb AND pg_has_role(d.datdba, 'USAGE') AND has_database_privilege('postgres','CONNECT'))
 FROM pg_roles r, pg_database d WHERE r.rolname=current_user AND d.datname=current_database()`).Scan(&database, &user, &permitted)
	if err != nil {
		return "", "", false, &RestoreError{Reason: "connect"}
	}
	return database, user, permitted && restorableDatabase(database), nil
}

func restoreURL(raw, database string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return "", failure("prepare", "unsupported_database_url")
	}
	query := parsed.Query()
	query.Set("application_name", "roomusic-restore")
	parsed.RawQuery = query.Encode()
	if database != "" {
		parsed.Path = "/" + database
		parsed.RawPath = ""
	}
	return parsed.String(), nil
}
func (s *Service) archiveMigrations(ctx context.Context, file *os.File, env []string) (MigrationSummary, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return MigrationSummary{}, err
	}
	output := &boundedBuffer{limit: 4 * 1024 * 1024}
	if err := s.command(ctx, "verify", "pg_restore", []string{"--data-only", "--schema=public", "--table=schema_migrations", "--file=-"}, env, file, output); err != nil {
		return MigrationSummary{}, err
	}
	if output.exceeded {
		return MigrationSummary{}, errors.New("迁移记录过大")
	}
	scanner := bufio.NewScanner(strings.NewReader(output.String()))
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	copying := false
	summary := MigrationSummary{}
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "COPY public.schema_migrations ") && strings.HasSuffix(line, " FROM stdin;") {
			copying = true
			continue
		}
		if line == `\.` {
			copying = false
			continue
		}
		if !copying {
			continue
		}
		version, err := strconv.ParseInt(strings.SplitN(line, "\t", 2)[0], 10, 64)
		if err != nil || version < 1 {
			return MigrationSummary{}, errors.New("迁移记录无效")
		}
		summary.Rows++
		if version > summary.Version {
			summary.Version = version
		}
	}
	if scanner.Err() != nil || copying {
		return MigrationSummary{}, errors.New("迁移记录不完整")
	}
	return summary, nil
}
func databaseMigrations(ctx context.Context, db *sql.DB) (MigrationSummary, error) {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('public.schema_migrations') IS NOT NULL`).Scan(&exists); err != nil {
		return MigrationSummary{}, err
	}
	if !exists {
		return MigrationSummary{}, nil
	}
	var summary MigrationSummary
	err := db.QueryRowContext(ctx, `SELECT COALESCE(max(version),0),count(*) FROM public.schema_migrations`).Scan(&summary.Version, &summary.Rows)
	return summary, err
}
func (r *RestoreSession) checkConnections(ctx context.Context) error {
	return connectionCount(r.db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND backend_type='client backend'`))
}

func connectionCount(row *sql.Row) error {
	var count int
	err := row.Scan(&count)
	if err != nil {
		return &RestoreError{Reason: "connect"}
	}
	if count > 0 {
		return &RestoreError{Reason: "connections", Connections: count}
	}
	return nil
}
func (r *RestoreSession) Restore(ctx context.Context) (RestoreResult, error) {
	if r.used || r.file == nil {
		return RestoreResult{}, &RestoreError{Reason: "prepare"}
	}
	r.used = true
	if r.recoverySafety != "" {
		at := r.service.now().UTC()
		result, err := r.rebuildOrEmpty(ctx, r.recoverySafety)
		if err != nil {
			return result, err
		}
		st := restoreState{
			Version: 1, ActorID: "cli",
			LastRestore: LastRestore{Name: r.Preview.Name, BackupCreatedAt: r.Preview.CreatedAt, RequestedAt: at},
		}
		if err = r.service.finishRestore(&st, "restored", ""); err != nil {
			return result, &RestoreError{Reason: "state_write"}
		}
		return result, nil
	}
	if err := r.checkConnections(ctx); err != nil {
		return RestoreResult{}, err
	}
	safety, err := r.safetyBackup(ctx)
	if err != nil {
		return RestoreResult{}, &RestoreError{Reason: "safety_backup"}
	}
	return r.rebuildOrEmpty(ctx, safety.Name)
}

// safetyBackup 在改库前导出当前数据库。这次备份失败时恢复不会进行，所以导出前的清理不能删掉正要恢复的文件。
func (r *RestoreSession) safetyBackup(ctx context.Context) (File, error) {
	return r.service.runReserved(ctx, r.db, export{
		source: SourcePreRestore, keep: r.Preview.Name, emptied: r.Preview.CurrentMigrations.Rows == 0,
	}, true)
}

// rebuildOrEmpty 供命令行恢复使用：导入失败后没有自动退回，要把目标库清空，
// 否则应用会在缺少数据、索引或约束的库上启动。网页恢复的退回会再次重建，不需要这一步。
func (r *RestoreSession) rebuildOrEmpty(ctx context.Context, safety string) (RestoreResult, error) {
	result, err := r.rebuild(ctx, safety)
	if r.partialImport {
		if clearErr := r.emptyDatabase(ctx); clearErr != nil {
			r.service.logger.Warn("无法清空导入到一半的数据库", "event", "backup.restore.clear_failed")
		}
	}
	return result, err
}

func (r *RestoreSession) emptyDatabase(ctx context.Context) error {
	// 用户中断恢复时也要清空。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	address, err := restoreURL(r.service.settings.DatabaseURL, "postgres")
	if err != nil {
		return err
	}
	maintenance, err := postgres.Connect(ctx, address)
	if err != nil {
		return err
	}
	defer maintenance.Close()
	// 被中断的并行导入可能还有会话没有退出。
	if _, err = maintenance.ExecContext(ctx, `DROP DATABASE IF EXISTS `+pgx.Identifier{r.Preview.Database}.Sanitize()+` WITH (FORCE)`); err != nil {
		return err
	}
	return r.createDatabase(ctx, maintenance)
}

func (r *RestoreSession) createDatabase(ctx context.Context, maintenance *sql.DB) error {
	_, err := maintenance.ExecContext(ctx, `CREATE DATABASE `+pgx.Identifier{r.Preview.Database}.Sanitize()+` OWNER `+pgx.Identifier{r.username}.Sanitize())
	return err
}

func (r *RestoreSession) rebuild(ctx context.Context, safety string) (RestoreResult, error) {
	result := RestoreResult{SafetyBackup: safety}
	fail := func(reason string) (RestoreResult, error) {
		return result, &RestoreError{Reason: reason, SafetyBackup: safety}
	}
	if r.db != nil {
		_ = r.db.Close()
		r.db = nil
	}
	maintenanceURL, err := restoreURL(r.service.settings.DatabaseURL, "postgres")
	if err != nil {
		return result, &RestoreError{Reason: "prepare"}
	}
	maintenance, err := postgres.Connect(ctx, maintenanceURL)
	if err != nil {
		return result, &RestoreError{Reason: "connect"}
	}
	defer maintenance.Close()
	if _, err = maintenance.ExecContext(ctx, `DROP DATABASE IF EXISTS `+pgx.Identifier{r.Preview.Database}.Sanitize()); err != nil {
		// 服务端明确拒绝 DROP 时数据库未改动；连接中断时无法确认结果，需要退回。
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			switch pgErr.Code {
			case "55006":
				return result, &RestoreError{Reason: "connections"}
			case "42501":
				return result, &RestoreError{Reason: "permission"}
			default:
				return result, &RestoreError{Reason: "prepare"}
			}
		}
		return fail("rebuild")
	}
	if err = r.createDatabase(ctx, maintenance); err != nil {
		return fail("rebuild")
	}
	if err = r.service.restoreArchive(ctx, r.file); err != nil {
		r.partialImport = true
		return fail("restore")
	}
	targetURL, err := restoreURL(r.service.settings.DatabaseURL, "")
	if err != nil {
		return fail("verify")
	}
	target, err := postgres.Connect(ctx, targetURL)
	if err != nil {
		return fail("verify")
	}
	defer target.Close()
	result.Migrations, err = databaseMigrations(ctx, target)
	if err != nil || result.Migrations != r.Preview.BackupMigrations {
		return fail("verify")
	}
	// 重做前的转储包含等待备份结束的运行。恢复后应停在撤销之前，即使转储文件已改名。
	if result.Migrations.Version >= 155 {
		if _, err := target.ExecContext(ctx, `UPDATE public.curation_redo_runs SET state='canceled', finished_at=clock_timestamp(), reason=NULL
 WHERE mode='redo_settled' AND state='running' AND stage='backup'`); err != nil {
			return fail("restore")
		}
	}
	if result.Migrations.Version >= 187 {
		if _, err := target.ExecContext(ctx, `UPDATE public.tag_writeback_runs SET state='canceled',waiting=NULL,
 finished_at=clock_timestamp(),reason='backup_restored' WHERE state='running'`); err != nil {
			return fail("restore")
		}
	}
	for _, name := range []string{"users", "releases", "tracks", "favorite_tracks", "favorite_albums"} {
		count := TableCount{Name: name}
		var exists bool
		if err = target.QueryRowContext(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+name).Scan(&exists); err != nil {
			return fail("verify")
		}
		count.Missing = !exists
		if exists {
			if err = target.QueryRowContext(ctx, `SELECT count(*) FROM `+pgx.Identifier{"public", name}.Sanitize()).Scan(&count.Rows); err != nil {
				return fail("verify")
			}
		}
		result.Tables = append(result.Tables, count)
	}
	return result, nil
}
