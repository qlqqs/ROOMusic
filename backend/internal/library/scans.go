package library

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/qlqq/roomusic/backend/internal/apicontract"
	"github.com/qlqq/roomusic/backend/internal/catalog"
	"github.com/qlqq/roomusic/backend/internal/catalog/ingest"
	"github.com/qlqq/roomusic/backend/internal/library/parser"
	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
	"github.com/qlqq/roomusic/backend/internal/platform/postgres"
	"github.com/qlqq/roomusic/backend/internal/platform/uuid"
)

var (
	// ErrScanNotFound 表示指定的扫描不存在。
	ErrScanNotFound = errors.New("scan not found")
	// ErrInvalidScanMode 表示扫描模式不受支持。
	ErrInvalidScanMode = errors.New("invalid scan mode")
	// ErrInvalidScanTrigger 表示扫描发起方不受支持。
	ErrInvalidScanTrigger = errors.New("invalid scan trigger")
	// ErrCoordinationUnavailable 表示无法取得或确认扫描互斥，因此没有创建扫描。
	ErrCoordinationUnavailable = errors.New("scan coordination unavailable")
	// ErrStartFailed 表示已取得扫描互斥，但定时时段查询或创建扫描记录失败。
	ErrStartFailed = errors.New("scan start failed")
	// ErrRedoRunning 表示全新重做已预留下一次扫描。
	ErrRedoRunning = errors.New("fresh redo owns next scan")
	// ErrDiagnosticsUnavailable 表示无法读取扫描的诊断汇总。
	ErrDiagnosticsUnavailable = errors.New("scan diagnostics unavailable")
	// ErrQuery 表示诊断明细查询本身没能执行；不带它的错误表示读取行失败。
	ErrQuery = errors.New("library query failed")
)

// scanAdvisoryLockClass 是扫描锁的固定类别（ASCII 的 SCAN）；第二个键限定当前 schema。
const scanAdvisoryLockClass int32 = 0x5343414e

const scanInterruptionTimeout = 10 * time.Second

const defaultStagingCleanupBudget = 2 * time.Minute

type stagingCleanupTx struct {
	*sql.Tx
	deadline time.Time
}

// 两张暂存表的删除共用预算；每条语句都由服务端先超时，以便回滚后继续使用持锁连接。
func (tx stagingCleanupTx) setStatementTimeout(ctx context.Context) error {
	ms := time.Until(tx.deadline).Milliseconds()
	if ms <= 0 {
		return context.DeadlineExceeded
	}
	_, err := tx.Tx.ExecContext(ctx, fmt.Sprintf("SET LOCAL statement_timeout=%d", ms))
	return err
}

func (tx stagingCleanupTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := tx.setStatementTimeout(ctx); err != nil {
		return nil, err
	}
	return tx.Tx.ExecContext(ctx, query, args...)
}

func (tx stagingCleanupTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := tx.setStatementTimeout(ctx); err != nil {
		return nil, err
	}
	return tx.Tx.QueryContext(ctx, query, args...)
}

func withStagingCleanup(connection ingest.TxBeginner, budget time.Duration, cleanup func(context.Context, stagingCleanupTx) error) error {
	if budget == 0 {
		budget = defaultStagingCleanupBudget
	}
	deadline := time.Now().Add(budget)
	ctx, cancel := context.WithDeadline(context.Background(), deadline.Add(15*time.Second))
	defer cancel()
	tx, err := connection.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := cleanup(ctx, stagingCleanupTx{Tx: tx, deadline: deadline}); err != nil {
		return err
	}
	return tx.Commit()
}

func clearInterruptedStaging(connection ingest.TxBeginner, ids []string, logger *slog.Logger) {
	if len(ids) == 0 {
		return
	}
	err := withStagingCleanup(connection, defaultStagingCleanupBudget, func(ctx context.Context, tx stagingCleanupTx) error {
		return ingest.ClearScansStaging(ctx, tx, ids)
	})
	if err != nil {
		logger.Warn("中断扫描暂存清理失败", "event", "library.scan.staging_cleanup_failed", "module", "library", "scan_count", len(ids), "error", err)
	}
}

func clearTerminalStaging(ctx context.Context, tx stagingCleanupTx) error {
	staged, err := ingest.StagedScanIDs(ctx, tx)
	if err != nil || len(staged) == 0 {
		return err
	}
	terminal, err := readScanIDs(tx.QueryContext(ctx, `SELECT id::text FROM scan_runs WHERE id=ANY($1::uuid[]) AND status <> 'running'`, staged))
	if err != nil {
		return err
	}
	return ingest.ClearScansStaging(ctx, tx, terminal)
}

func (service *Service) reclaimScanStaging(connection *sql.Conn, scanID string) {
	ctx := context.Background()
	err := service.tryReclaimScanStaging(ctx, connection, scanID)
	if err == nil {
		return
	}
	var failure interface{ SQLState() string }
	if errors.As(err, &failure) {
		switch failure.SQLState() {
		case "55P03", "57014":
			service.logger.Debug("跳过扫描暂存空间回收", "event", "library.scan.staging_reclaim_skipped", "scan_run_id", scanID, "reason", "lock_or_timeout")
			return
		}
	}
	service.logger.Warn("扫描暂存空间回收失败", "event", "library.scan.staging_reclaim_failed", "scan_run_id", scanID, "error", err)
}

func (service *Service) tryReclaimScanStaging(ctx context.Context, connection *sql.Conn, scanID string) error {
	tx, err := connection.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout='50ms'; SET LOCAL statement_timeout='750ms'`); err != nil {
		return err
	}
	if active, err := service.scanStagingBackupRunning(ctx, tx, scanID); err != nil || active {
		return err
	}
	// 先在读锁下检查死元组，让排他锁内的复查可以利用缓存和索引上的死条目标记。
	if empty, err := ingest.ScanObservationsEmpty(ctx, tx); err != nil || !empty {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SET LOCAL statement_timeout='75ms'`); err != nil {
		return err
	}
	if active, err := service.scanStagingBackupRunning(ctx, tx, scanID); err != nil || active {
		return err
	}
	if err := ingest.ReclaimEmptyScanObservations(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (service *Service) scanStagingBackupRunning(ctx context.Context, tx *sql.Tx, scanID string) (bool, error) {
	backupRunning, err := postgres.BackupLockHeld(ctx, tx)
	if backupRunning {
		service.logger.Debug("跳过扫描暂存空间回收", "event", "library.scan.staging_reclaim_skipped", "scan_run_id", scanID, "reason", "backup_running")
	}
	return backupRunning, err
}

// TryLockScanCoordination 尝试在事务内取得同一 schema 的扫描协调锁，提交或回滚时自动释放。
// 返回 false 表示已有持锁者，调用方不得修改扫描根路径。
func TryLockScanCoordination(ctx context.Context, tx *sql.Tx) (bool, error) {
	var acquired bool
	err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock($1::int, hashtext(current_schema()))`, scanAdvisoryLockClass).Scan(&acquired)
	return acquired, err
}

type scanExecution struct {
	connection *sql.Conn
	lockClass  int32
	lockKey    int32
	backendPID int32
}

func acquireScanExecution(ctx context.Context, database *sql.DB) (*scanExecution, bool, error) {
	if database.Stats().MaxOpenConnections == 1 {
		return nil, false, errors.New("scan coordination requires a connection for control requests")
	}
	connection, err := database.Conn(ctx)
	if err != nil {
		return nil, false, err
	}
	execution, acquired, err := lockScanSession(ctx, connection)
	if err != nil || !acquired {
		_ = connection.Close()
		return nil, false, err
	}
	return execution, true, nil
}

func TryLockScanSession(ctx context.Context, connection *sql.Conn) (func(context.Context) error, bool, error) {
	execution, acquired, err := lockScanSession(ctx, connection)
	if err != nil || !acquired {
		return nil, false, err
	}
	return execution.release, true, nil
}

func lockScanSession(ctx context.Context, connection *sql.Conn) (*scanExecution, bool, error) {
	execution := &scanExecution{connection: connection}
	var acquired bool
	// 在取得锁的同一条语句中保存实际键值，解锁不再依赖可能变化的 search_path。
	// 后端 pid 供整理阶段从其他连接中断 holder 上的语句。
	if err := connection.QueryRowContext(ctx, `SELECT lock_class,lock_key,pg_try_advisory_lock(lock_class,lock_key),pg_backend_pid()
		FROM (SELECT $1::int AS lock_class,hashtext(current_schema()) AS lock_key) AS scan_lock`, scanAdvisoryLockClass).
		Scan(&execution.lockClass, &execution.lockKey, &acquired, &execution.backendPID); err != nil {
		connection.Raw(func(any) error { return driver.ErrBadConn })
		return nil, false, err
	}
	if !acquired {
		return nil, false, nil
	}
	return execution, true, nil
}

func (execution *scanExecution) release(ctx context.Context) error {
	var unlocked bool
	if err := execution.connection.QueryRowContext(ctx, "SELECT pg_advisory_unlock($1::int,$2::int)", execution.lockClass, execution.lockKey).Scan(&unlocked); err != nil {
		execution.connection.Raw(func(any) error { return driver.ErrBadConn })
		return err
	}
	if !unlocked {
		return errors.New("scan advisory lock was not held")
	}
	return nil
}

func (execution *scanExecution) close(ctx context.Context) error {
	if execution == nil || execution.connection == nil {
		return nil
	}
	return errors.Join(execution.release(ctx), execution.connection.Close())
}

type Scan struct {
	ID                string             `json:"id"`
	ScanRunID         string             `json:"scan_run_id"`
	Status            string             `json:"status"`
	Mode              string             `json:"mode"`
	Trigger           string             `json:"trigger"`
	StartedAt         time.Time          `json:"started_at"`
	FinishedAt        *time.Time         `json:"finished_at"`
	CancelRequestedAt *time.Time         `json:"cancel_requested_at"`
	Diagnostics       DiagnosticsSummary `json:"diagnostics"`
	SkippedFiles      *int64             `json:"skipped_files"`
	Progress          *ScanProgress      `json:"progress"`
	RootProgress      *RootProgress      `json:"-"`
	ReportStatus      string             `json:"report_status"`
}

type DiagnosticCount struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count"`
}

type DiagnosticsSummary struct {
	Total  int64             `json:"total"`
	Counts []DiagnosticCount `json:"counts"`
}

type Diagnostic struct {
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	Path    *string `json:"path"`
	Message string  `json:"message"`
}

func scanRow(row interface{ Scan(...any) error }) (Scan, error) {
	result := Scan{Diagnostics: DiagnosticsSummary{Counts: []DiagnosticCount{}}}
	var finishedAt, cancelRequestedAt sql.NullTime
	var skippedFiles sql.NullInt64
	var feedback feedbackRow
	destinations := append([]any{&result.ID, &result.Status, &result.Mode, &result.Trigger, &result.StartedAt, &finishedAt, &cancelRequestedAt, &skippedFiles}, feedback.destinations()...)
	err := row.Scan(destinations...)
	result.ScanRunID = result.ID
	if finishedAt.Valid {
		value := finishedAt.Time
		result.FinishedAt = &value
	}
	if cancelRequestedAt.Valid {
		value := cancelRequestedAt.Time
		result.CancelRequestedAt = &value
	}
	if skippedFiles.Valid {
		value := skippedFiles.Int64
		result.SkippedFiles = &value
	}
	feedback.apply(&result)
	return result, err
}

const scanSelectColumns = "id::text,status,scan_mode,trigger_kind,started_at,finished_at,cancel_requested_at,skipped_files" + scanFeedbackColumns

// GetScan 读取一次扫描及其诊断汇总；不存在时返回 ErrScanNotFound。
func (service *Service) GetScan(ctx context.Context, id string) (Scan, error) {
	result, err := scanRow(service.database.QueryRowContext(ctx, "SELECT "+scanSelectColumns+" FROM scan_runs WHERE id=$1::uuid", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Scan{}, ErrScanNotFound
	}
	if err != nil {
		return Scan{}, err
	}
	result.Diagnostics, err = loadScanDiagnosticsSummary(ctx, service.database, id)
	return result, err
}

// activeScan 读取最早开始的运行中扫描；没有时返回 sql.ErrNoRows。
func (service *Service) activeScan(ctx context.Context) (Scan, error) {
	result, err := scanRow(service.database.QueryRowContext(ctx, "SELECT "+scanSelectColumns+" FROM scan_runs WHERE status='running' ORDER BY started_at,id LIMIT 1"))
	if err != nil {
		return Scan{}, err
	}
	result.Diagnostics, err = loadScanDiagnosticsSummary(ctx, service.database, result.ID)
	return result, err
}

// ScanPage 是一页扫描记录与扫描总数。
type ScanPage struct {
	Items []Scan
	Total int64
}

// ListScans 按开始时间倒序（同一时间按 ID 倒序）读取一页扫描及其诊断汇总；page 从 1 起，调用方已校验 page 与 pageSize。
// 超出末页时 Items 为空而 Total 照常。总数与当前页是两次查询，不保证同一快照；诊断汇总对整页只查一次，不逐条查询。
func (service *Service) ListScans(ctx context.Context, page, pageSize int) (ScanPage, error) {
	var total int64
	if err := service.database.QueryRowContext(ctx, "SELECT COUNT(*) FROM scan_runs").Scan(&total); err != nil {
		return ScanPage{}, fmt.Errorf("count scans: %w", err)
	}
	items, err := service.scanRunsPage(ctx, pageSize, (page-1)*pageSize)
	if err != nil {
		return ScanPage{}, err
	}
	ids := make([]string, len(items))
	for index, item := range items {
		ids[index] = item.ID
	}
	summaries, err := loadScanDiagnosticsSummaries(ctx, service.database, ids)
	if err != nil {
		return ScanPage{}, fmt.Errorf("load scan diagnostics: %w", err)
	}
	for index := range items {
		items[index].Diagnostics = summaries[items[index].ID]
	}
	return ScanPage{Items: items, Total: total}, nil
}

// scanRunsPage 读取一页扫描行；读完并关闭结果集后才返回，调用方可以接着用同一连接池发起下一个查询。
func (service *Service) scanRunsPage(ctx context.Context, limit, offset int) ([]Scan, error) {
	rows, err := service.database.QueryContext(ctx, "SELECT "+scanSelectColumns+" FROM scan_runs ORDER BY started_at DESC,id DESC LIMIT $1 OFFSET $2", limit, offset)
	if err != nil {
		return nil, fmt.Errorf("query scans: %w", err)
	}
	defer rows.Close()
	items := []Scan{}
	for rows.Next() {
		item, err := scanRow(rows)
		if err != nil {
			return nil, fmt.Errorf("read scan: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read scans: %w", err)
	}
	return items, nil
}

type scanDiagnosticsQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func loadScanDiagnosticsSummary(ctx context.Context, queryer scanDiagnosticsQuerier, scanID string) (DiagnosticsSummary, error) {
	summaries, err := loadScanDiagnosticsSummaries(ctx, queryer, []string{scanID})
	if err != nil {
		return DiagnosticsSummary{}, err
	}
	return summaries[scanID], nil
}

// maxDiagnosticKinds 是单次扫描的诊断种类上限；超过说明数据异常，读取失败而不是截断。
const maxDiagnosticKinds = 100

// loadScanDiagnosticsSummaries 用一次分组查询读取多个扫描的诊断汇总，每个传入的扫描都有一项（没有诊断时为空汇总）。
// 单个扫描的读取（loadScanDiagnosticsSummary）也经过这里，所以列表与详情的诊断计数一致。
func loadScanDiagnosticsSummaries(ctx context.Context, queryer scanDiagnosticsQuerier, scanIDs []string) (map[string]DiagnosticsSummary, error) {
	summaries := make(map[string]DiagnosticsSummary, len(scanIDs))
	for _, scanID := range scanIDs {
		summaries[scanID] = DiagnosticsSummary{Counts: []DiagnosticCount{}}
	}
	if len(scanIDs) == 0 {
		return summaries, nil
	}
	// 每个扫描至多 maxDiagnosticKinds 种；多取一行用来发现超出上限。
	rows, err := queryer.QueryContext(ctx, `SELECT scan_run_id::text,kind,COUNT(*) FROM scan_diagnostics WHERE scan_run_id=ANY($1::uuid[]) GROUP BY scan_run_id,kind ORDER BY scan_run_id,kind LIMIT $2`, scanIDs, len(scanIDs)*maxDiagnosticKinds+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var scanID string
		var item DiagnosticCount
		if err := rows.Scan(&scanID, &item.Kind, &item.Count); err != nil {
			return nil, err
		}
		summary := summaries[scanID]
		if len(summary.Counts) == maxDiagnosticKinds {
			return nil, errors.New("scan diagnostic kinds exceed bound")
		}
		item.Kind = safeDiagnosticKind(item.Kind)
		summary.Total += item.Count
		summary.Counts = append(summary.Counts, item)
		summaries[scanID] = summary
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return summaries, nil
}

func safeDiagnosticKind(kind string) string {
	kind = strings.TrimSpace(kind)
	if kind == "" || len(kind) > 64 {
		return "unknown"
	}
	for _, character := range kind {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '_' {
			return "unknown"
		}
	}
	return kind
}

const incompleteFileMessage = "文件不完整，可能还在下载"

var scanProcessIsRoot = os.Geteuid() == 0

func safeDiagnosticMessage(kind, _ string, locale i18n.Locale) string {
	// 网络存储的 root_squash 针对 root 身份，只有以 root 运行时才提示这种可能。
	if scanProcessIsRoot {
		switch kind {
		case "permission_error":
			return i18n.T(
				"以 root 运行仍读不了这个文件。音乐在网络存储上时 root 可能被降权（如开了 root_squash 的 NFS），请把 PUID、PGID 改为音乐目录的属主。",
				"The file can't be read even as root. If the music is on network storage, root may be squashed (for example NFS with root_squash). Set PUID and PGID to the owner of the music folder.",
			).In(locale)
		case "walk_error":
			return i18n.T(
				"以 root 运行仍读不了这个文件夹。音乐在网络存储上时 root 可能被降权（如开了 root_squash 的 NFS），请把 PUID、PGID 改为音乐目录的属主。",
				"The folder can't be read even as root. If the music is on network storage, root may be squashed (for example NFS with root_squash). Set PUID and PGID to the owner of the music folder.",
			).In(locale)
		case "root_unavailable":
			return i18n.T(
				"注册目录当前不可用。如果它在网络存储上，以 root 运行时可能被降权（如开了 root_squash 的 NFS），请把 PUID、PGID 改为音乐目录的属主。",
				"The registered music folder is unavailable. If it's on network storage, root may be squashed (for example NFS with root_squash). Set PUID and PGID to the owner of the music folder.",
			).In(locale)
		}
	}

	switch kind {
	case "root_empty":
		return i18n.T("目录是空的，可能还没挂载", "The directory is empty. It may not be mounted.").In(locale)
	case "artwork_unreadable":
		return i18n.T("封面文件读不了", "The cover image file could not be read.").In(locale)
	case "root_unavailable":
		return i18n.T("注册目录当前不可用", "The registered music folder is unavailable.").In(locale)
	case "walk_error":
		return i18n.T("文件夹读不了", "The folder could not be read.").In(locale)
	case "broken_or_escaped_link":
		return i18n.T("文件链接目标不可安全读取", "The file link target could not be read safely.").In(locale)
	case "unsupported_cue":
		return i18n.T("CUE 文件无法安全处理", "The CUE file could not be processed safely.").In(locale)
	case ingest.PlanDiagnosticFingerprintFailure:
		return i18n.T("音频内容读不了，文件可能已损坏", "The audio content could not be read. The file may be damaged.").In(locale)
	case "parse_failure":
		return i18n.T("音频文件解析失败", "The audio file could not be parsed.").In(locale)
	case "unsupported_format":
		return i18n.T("音频格式暂不支持", "This audio format is unsupported.").In(locale)
	case "incomplete_file":
		return i18n.T(incompleteFileMessage, "The file is incomplete. It may still be downloading.").In(locale)
	case "staging_write_failure", "staging_read_failure":
		return i18n.T("扫描观察暂存失败", "Scan observations could not be staged.").In(locale)
	case "non_regular_file":
		return i18n.T("音频来源不是普通文件", "The audio source is not a regular file.").In(locale)
	case "catalog_write_failure":
		return i18n.T("发行目录保存失败", "The release catalog could not be saved.").In(locale)
	case "artwork_failure":
		return i18n.T("封面处理失败", "The cover image could not be processed.").In(locale)
	case "rip_log_unreadable":
		return i18n.T("抓轨日志无法读取", "The ripping log could not be read.").In(locale)
	case "database_error":
		return i18n.T("扫描数据库操作失败", "A scan database operation failed.").In(locale)
	default:
		return i18n.T("扫描发现需要检查的问题", "The scan found an issue that needs review.").In(locale)
	}
}

const (
	ScanModeIncremental  = apicontract.ScanModeIncremental
	ScanModeFull         = apicontract.ScanModeFull
	ScanTriggerUpgrade   = "upgrade"
	ScanTriggerManual    = "manual"
	ScanTriggerScheduled = "scheduled"
)

// StartOptions 选择扫描模式与发起方；省略选项时按手动增量扫描处理，空发起方默认为手动。
type StartOptions struct {
	Mode          string
	Trigger       string
	fileIDKeys    map[string][]string
	scheduledSlot time.Time
	prepare       prepareScan
	onCreate      func(*sql.Tx, string) error
	redo          bool
}

// StartResult 是 StartScan 的结果：Started 为 true 表示新建了扫描；false 表示已有扫描在运行或定时时段已扫描。
type StartResult struct {
	Scan    Scan
	Started bool
}

// ReserveFreshRedo 在登记备份阶段前排除普通扫描，包括已取锁但尚未提交扫描行的启动请求。
func (service *Service) ReserveFreshRedo(ctx context.Context, tx *sql.Tx) (bool, error) {
	acquired, err := TryLockScanCoordination(ctx, tx)
	if err != nil || !acquired {
		return false, err
	}
	var available bool
	err = tx.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM scan_runs WHERE status='running')`).Scan(&available)
	return available, err
}

// StartFullScan 在同一事务内登记全量扫描与发起它的整理运行，提交后才启动扫描器。
func (service *Service) StartFullScan(ctx context.Context, onCreate func(*sql.Tx, string) error) (bool, error) {
	result, err := service.StartScan(ctx, StartOptions{Mode: ScanModeFull, onCreate: onCreate, redo: true})
	return result.Started, err
}

// CancelFullScan 在整理运行的取消事务内登记同一扫描的取消请求。
func (service *Service) CancelFullScan(ctx context.Context, tx *sql.Tx, scanID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE scan_runs SET cancel_requested_at=coalesce(cancel_requested_at,now()) WHERE id=$1 AND status='running'`, scanID)
	return err
}

// StartScan 启动一次扫描；已有扫描在运行（本进程或其他进程）时返回该扫描而不新建。
// 整个调用持有 scanMutex，所以同一进程内的并发启动请求只会创建一个扫描。
// 参数无效返回对应校验错误；协调失败带 ErrCoordinationUnavailable，锁内查询或创建记录失败带 ErrStartFailed。
func (service *Service) StartScan(ctx context.Context, options ...StartOptions) (StartResult, error) {
	mode := ScanModeIncremental
	trigger := ScanTriggerManual
	var scheduledSlot time.Time
	if len(options) > 1 {
		return StartResult{}, ErrInvalidScanMode
	}
	if len(options) == 1 {
		mode = options[0].Mode
		scheduledSlot = options[0].scheduledSlot
		if options[0].Trigger != "" {
			trigger = options[0].Trigger
		}
	}
	if mode != ScanModeIncremental && mode != ScanModeFull {
		return StartResult{}, ErrInvalidScanMode
	}
	if trigger != ScanTriggerManual && trigger != ScanTriggerScheduled && trigger != ScanTriggerUpgrade {
		return StartResult{}, ErrInvalidScanTrigger
	}
	service.scanMutex.Lock()
	defer service.scanMutex.Unlock()
	if service.runningScan != "" {
		scan, err := service.GetScan(ctx, service.runningScan)
		if err != nil {
			return StartResult{}, err
		}
		return StartResult{Scan: scan}, nil
	}
	execution, acquired, err := acquireScanExecution(ctx, service.database)
	if err != nil {
		return StartResult{}, fmt.Errorf("%w: %v", ErrCoordinationUnavailable, err)
	}
	if !acquired {
		scan, queryErr := service.activeScan(ctx)
		if queryErr == nil {
			return StartResult{Scan: scan}, nil
		}
		return StartResult{}, fmt.Errorf("%w: %v", ErrCoordinationUnavailable, queryErr)
	}
	var pending bool
	err = execution.connection.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM tag_writeback_files
	 WHERE state='writing' AND (pending->>'Inode')::numeric>0)`).Scan(&pending)
	if err != nil || pending {
		return StartResult{}, errors.Join(ErrCoordinationUnavailable, err, execution.close(context.WithoutCancel(ctx)))
	}
	// 取得锁后再次检查，关闭调度快照到获取锁之间其他实例已完成扫描的窗口。
	if trigger == ScanTriggerScheduled && !scheduledSlot.IsZero() {
		scan, queryErr := scanRow(execution.connection.QueryRowContext(ctx,
			"SELECT "+scanSelectColumns+" FROM scan_runs WHERE whole_library AND started_at >= $1 ORDER BY started_at DESC,id DESC LIMIT 1", scheduledSlot))
		if !errors.Is(queryErr, sql.ErrNoRows) {
			if queryErr == nil {
				scan.Diagnostics, queryErr = loadScanDiagnosticsSummary(ctx, execution.connection, scan.ID)
			}
			_ = execution.close(context.Background())
			if queryErr != nil {
				return StartResult{}, fmt.Errorf("%w: %v", ErrStartFailed, queryErr)
			}
			return StartResult{Scan: scan}, nil
		}
	}
	transaction, err := execution.connection.BeginTx(ctx, nil)
	if err != nil {
		_ = execution.close(context.Background())
		return StartResult{}, fmt.Errorf("%w: %v", ErrStartFailed, err)
	}
	defer transaction.Rollback()
	if len(options) == 0 || !options[0].redo {
		var reserved bool
		err := transaction.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM curation_redo_runs
 WHERE state='running' AND mode='redo_settled' AND scan_id IS NULL AND stage IN ('backup','reset','scan'))`).Scan(&reserved)
		if err != nil || reserved {
			_ = transaction.Rollback()
			_ = execution.close(context.Background())
			if err != nil {
				return StartResult{}, fmt.Errorf("%w: %v", ErrStartFailed, err)
			}
			return StartResult{}, ErrRedoRunning
		}
	}
	if _, err := recoverScanRows(ctx, transaction); err != nil {
		_ = transaction.Rollback()
		_ = execution.close(context.Background())
		return StartResult{}, fmt.Errorf("%w: %v", ErrStartFailed, err)
	}
	var targets scanTargets
	if len(options) == 1 && options[0].prepare != nil {
		targets, err = options[0].prepare(ctx, transaction)
		if err != nil || len(targets) == 0 {
			_ = transaction.Rollback()
			_ = execution.close(context.Background())
			return StartResult{}, err
		}
	}
	var scanID string
	err = transaction.QueryRowContext(ctx, "SELECT id::text FROM scan_runs WHERE upgrade_pending FOR NO KEY UPDATE").Scan(&scanID)
	if err == nil && trigger != ScanTriggerUpgrade {
		_ = transaction.Rollback()
		_ = execution.close(context.Background())
		scan, err := service.GetScan(ctx, scanID)
		return StartResult{Scan: scan}, err
	}
	switch {
	case err == nil:
		_, err = transaction.ExecContext(ctx, "UPDATE scan_runs SET upgrade_pending=false WHERE id=$1", scanID)
	case errors.Is(err, sql.ErrNoRows) && trigger == ScanTriggerUpgrade:
		_ = transaction.Rollback()
		_ = execution.close(context.Background())
		return StartResult{}, nil
	case errors.Is(err, sql.ErrNoRows):
		scanID = uuid.New()
		_, err = transaction.ExecContext(ctx, newScanSQL, scanID, mode, trigger, targets == nil, false)
	}
	if err != nil {
		_ = transaction.Rollback()
		_ = execution.close(context.Background())
		return StartResult{}, fmt.Errorf("%w: %v", ErrStartFailed, err)
	}
	if len(options) == 1 && options[0].onCreate != nil {
		if err := options[0].onCreate(transaction, scanID); err != nil {
			_ = transaction.Rollback()
			_ = execution.close(context.Background())
			return StartResult{}, err
		}
	}
	if err := transaction.Commit(); err != nil {
		_ = transaction.Rollback()
		_ = execution.close(context.Background())
		// 数据库可能已经提交，而客户端在收到确认前断开。此时没有启动扫描协程。
		if recovered, recoveryErr := service.persistScanInterruption(scanID, "start_failed", true); recoveryErr != nil {
			service.logger.Error("scan start recovery failed", "event", "library.scan.start_recovery_failed", "scan_run_id", scanID, "error", recoveryErr)
		} else if recovered {
			service.logger.Info("scan recovered after start failure", "event", "library.scan.start_recovered", "scan_run_id", scanID, "outcome", "incomplete")
		}
		return StartResult{}, fmt.Errorf("%w: %v", ErrStartFailed, err)
	}
	service.runningScan = scanID
	service.scanWorkers.Add(1)
	go func() {
		defer service.scanWorkers.Done()
		service.runScan(scanID, execution, mode, targets)
	}()
	scan, err := service.GetScan(ctx, scanID)
	if err != nil {
		return StartResult{}, err
	}
	return StartResult{Scan: scan, Started: true}, nil
}

func (service *Service) ScanRunning(ctx context.Context) (bool, error) {
	var running bool
	err := service.database.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM scan_runs WHERE status='running')`).Scan(&running)
	return running, err
}

func (service *Service) StartIncrementalScan(ctx context.Context) (bool, error) {
	result, err := service.StartScan(ctx)
	return result.Scan.Status == "running", err
}

// ActiveScan 返回最早开始的运行中扫描；没有运行中的扫描时返回 nil。
func (service *Service) ActiveScan(ctx context.Context) (*Scan, error) {
	scan, err := service.activeScan(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &scan, nil
}

// CancelResult 是 CancelScan 的结果：Requested 为 true 表示扫描仍在运行，取消请求已持久化（含重复请求）；
// false 表示扫描已处于终态，无需取消。
type CancelResult struct {
	Scan      Scan
	Requested bool
}

// CancelScan 持久化对运行中扫描的取消请求，重复请求不改变首次的取消时间。请求不等待扫描 worker 结束。
// 扫描不存在时返回 ErrScanNotFound；读取诊断汇总失败时错误带 ErrDiagnosticsUnavailable。
func (service *Service) CancelScan(ctx context.Context, id, actorID string) (CancelResult, error) {
	transaction, err := service.database.BeginTx(ctx, nil)
	if err != nil {
		return CancelResult{}, err
	}
	defer transaction.Rollback()
	scan, err := scanRow(transaction.QueryRowContext(ctx, "SELECT "+scanSelectColumns+" FROM scan_runs WHERE id=$1::uuid FOR NO KEY UPDATE", id))
	if errors.Is(err, sql.ErrNoRows) {
		return CancelResult{}, ErrScanNotFound
	}
	if err != nil {
		return CancelResult{}, err
	}
	requested := false
	if scan.Status == "running" {
		scan, err = scanRow(transaction.QueryRowContext(ctx, "UPDATE scan_runs SET cancel_requested_at=COALESCE(cancel_requested_at,NOW()) WHERE id=$1::uuid RETURNING "+scanSelectColumns, id))
		if err != nil {
			return CancelResult{}, err
		}
		requested = true
	}
	scan.Diagnostics, err = loadScanDiagnosticsSummary(ctx, transaction, id)
	if err != nil {
		return CancelResult{}, fmt.Errorf("%w: %v", ErrDiagnosticsUnavailable, err)
	}
	if err := transaction.Commit(); err != nil {
		return CancelResult{}, err
	}
	service.logger.Info("scan cancellation requested", "event", "library.scan.cancel_requested", "scan_run_id", id, "actor_id", actorID)
	return CancelResult{Scan: scan, Requested: requested}, nil
}

// DiagnosticsPage 是扫描的诊断明细（最多 100 条）与汇总。
type DiagnosticsPage struct {
	Items   []Diagnostic
	Summary DiagnosticsSummary
}

// Diagnostics 读取扫描的有界诊断。路径只有通过安全相对引用校验才会返回，消息由诊断类别决定，
// 不回显存储的原文。扫描不存在时返回 ErrScanNotFound；读取扫描失败时错误带 ErrDiagnosticsUnavailable；
// 明细查询无法执行时错误带 ErrQuery，读取行失败时为原始错误。
func (service *Service) Diagnostics(ctx context.Context, scanID string) (DiagnosticsPage, error) {
	scan, err := service.GetScan(ctx, scanID)
	if errors.Is(err, ErrScanNotFound) {
		return DiagnosticsPage{}, ErrScanNotFound
	}
	if err != nil {
		return DiagnosticsPage{}, fmt.Errorf("%w: %v", ErrDiagnosticsUnavailable, err)
	}
	rows, err := service.database.QueryContext(ctx, "SELECT id::text,kind,COALESCE(relative_path,''),message FROM scan_diagnostics WHERE scan_run_id=$1::uuid ORDER BY id LIMIT 100", scanID)
	if err != nil {
		return DiagnosticsPage{}, fmt.Errorf("%w: %v", ErrQuery, err)
	}
	defer rows.Close()
	items := []Diagnostic{}
	for rows.Next() {
		var kind, relativePath, message string
		var id string
		if err := rows.Scan(&id, &kind, &relativePath, &message); err != nil {
			return DiagnosticsPage{}, err
		}
		item := Diagnostic{ID: id, Kind: safeDiagnosticKind(kind), Message: safeDiagnosticMessage(kind, message, i18n.FromContext(ctx))}
		if safePath, safe := catalog.SafeRelativeSourceRef(relativePath); safe {
			item.Path = &safePath
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return DiagnosticsPage{}, err
	}
	return DiagnosticsPage{Items: items, Summary: scan.Diagnostics}, nil
}

const newScanSQL = `INSERT INTO scan_runs(id,status,started_at,feedback_version,phase,progress_ppm,phase_completed,phase_total,
 progress_updated_at,progress_seq,files_counted,files_processed,count_complete,files_changed,roots_total,report_state,
 skipped_files,scan_mode,trigger_kind,whole_library,upgrade_pending)
 VALUES($1::uuid,'running',NOW(),1,'counting',0,0,0,NOW(),0,0,0,false,false,0,'pending',0,$2,$3,$4,$5)`

// registerUpgradeScan 与成功终态共用调度行。未记录版本的旧库在首次启动时补扫一次。
func registerUpgradeScan(ctx context.Context, tx *sql.Tx) error {
	var parserVersion, groupingVersion sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT parser_version,grouping_version FROM scan_schedule WHERE id=1 FOR UPDATE").Scan(&parserVersion, &groupingVersion); err != nil {
		return err
	}
	if parserVersion.Valid && parserVersion.Int64 == parser.CommonVersion && groupingVersion.Valid && groupingVersion.Int64 == ingest.GroupingVersion {
		return nil
	}
	var needed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM library_roots WHERE status='active')
		  AND EXISTS (SELECT FROM scan_runs WHERE whole_library AND status='succeeded')
		  AND NOT EXISTS (SELECT FROM scan_runs WHERE trigger_kind='upgrade' AND status='running')`).Scan(&needed); err != nil || !needed {
		return err
	}
	_, err := tx.ExecContext(ctx, newScanSQL, uuid.New(), ScanModeIncremental, ScanTriggerUpgrade, true, true)
	return err
}

// RecoverInterruptedScans 把上次进程遗留的运行中扫描标为 incomplete。仍有存活的扫描持有者时什么也不做。
func RecoverInterruptedScans(ctx context.Context, database *sql.DB) (err error) {
	holder, acquired, err := acquireScanExecution(ctx, database)
	if err != nil {
		return fmt.Errorf("acquire scan recovery lock: %w", err)
	}
	if !acquired {
		tx, err := database.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := registerUpgradeScan(ctx, tx); err != nil {
			return err
		}
		return tx.Commit()
	}
	defer func() {
		if closeErr := holder.close(context.Background()); closeErr != nil && err == nil {
			err = fmt.Errorf("release scan recovery lock: %w", closeErr)
		}
	}()
	transaction, err := holder.connection.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin scan recovery: %w", err)
	}
	defer transaction.Rollback()
	interrupted, err := recoverScanRows(ctx, transaction)
	if err != nil {
		return fmt.Errorf("recover interrupted scans: %w", err)
	}
	if err := registerUpgradeScan(ctx, transaction); err != nil {
		return err
	}
	if err := transaction.Commit(); err != nil {
		return err
	}
	clearInterruptedStaging(holder.connection, interrupted, slog.Default())
	return nil
}

// 调用者持有协调锁；返回本事务转为终态的扫描，供提交后清理暂存。
func recoverScanRows(ctx context.Context, tx *sql.Tx) ([]string, error) {
	var interrupted []string
	for {
		ids, err := readScanIDs(tx.QueryContext(ctx, `SELECT id::text FROM scan_runs WHERE status='running' AND NOT upgrade_pending ORDER BY id LIMIT 256 FOR NO KEY UPDATE`))
		if err != nil {
			return nil, err
		}
		if len(ids) == 0 {
			return interrupted, nil
		}
		updated, err := markScansInterrupted(ctx, tx, ids, "process_restarted")
		if err != nil {
			return nil, err
		}
		interrupted = append(interrupted, updated...)
	}
}

func markScansInterrupted(ctx context.Context, tx *sql.Tx, ids []string, reason string) ([]string, error) {
	return readScanIDs(tx.QueryContext(ctx, `UPDATE scan_runs SET status='incomplete',finished_at=NOW(),error_message=$2,
 report_state=CASE WHEN feedback_version=1 THEN 'unavailable' ELSE report_state END
 WHERE id=ANY($1::uuid[]) AND status='running' AND NOT upgrade_pending RETURNING id::text`, ids, reason))
}

func readScanIDs(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// 补写使用连接池中的独立事务，避免沿用已超时的上下文或已失效的扫描连接。
// 仅在目标扫描确实转为未完成且事务提交成功时返回 true。
func (service *Service) persistScanInterruption(scanID, reason string, requireCoordination bool) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), scanInterruptionTimeout)
	defer cancel()
	tx, err := service.database.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if requireCoordination {
		// 启动失败时原锁已释放，重新取得锁才能排除升级扫描已被其他执行器接手的情况。
		acquired, err := TryLockScanCoordination(ctx, tx)
		if err != nil {
			return false, err
		}
		if !acquired {
			return false, ErrCoordinationUnavailable
		}
	}
	interrupted, err := markScansInterrupted(ctx, tx, []string{scanID}, reason)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	clearInterruptedStaging(service.database, interrupted, service.logger.With("scan_run_id", scanID))
	return len(interrupted) > 0, nil
}
