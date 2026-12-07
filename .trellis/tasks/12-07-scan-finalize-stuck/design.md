# 设计

## 范围

只改 `backend/internal/library`（扫描收尾、重启恢复）。不加迁移，不改接口和前端。

## 补写终态

- `runScan` 收到 `finalizeScan` 的错误后：
  1. 照旧记 ERROR 级 `library.scan.terminal_write_failed`（`scan_run_id`、`error`）。
  2. 用 `service.database`（连接池里的新连接）和新的短期限 context 开事务补写。原扫描连接可能已因超时断开，不用它（见 `scan-feedback-contracts.md`：强制取消后不能继续用失效 holder 写终态）。协调锁仍由原连接持有，`runScan` 的 defer 之后才释放；如果原连接已断，锁随会话释放。补写只改 `id=$1 AND status='running'` 的行，不会碰到别的扫描。
  3. 补写成功记 `library.scan.finalize_recovered`（`outcome=incomplete`），失败记 ERROR 级 `library.scan.finalize_recovery_failed`。
- 从 `recoverScanRows` 抽出 `markScansInterrupted(ctx, tx, ids []string, reason string)`：更新状态、`finished_at`、`error_message`、`report_state`，并 `ingest.ClearScansStaging`。`recoverScanRows` 传 `process_restarted`，收尾补写传 `finalize_failed`。

## 期限

- `const scanFinalizeTimeout = 120 * time.Minute`，`Service` 上加一个只在测试里改的字段（零值用常量）。
- 停机：`main.go` 只等 10 秒，进程退出时收尾事务回滚，重启恢复照旧，不另做处理。

## 已知取舍

- 收尾持有写入锁（`ingest.LockProjectionWrites`）期间，其他整理写入会等待。期限放宽后，最坏情况下要等的时间也变长；这是用户选择 120 分钟时接受的代价。
- 已领取的成员确认窗口在收尾失败后保持“已尝试”，与普通失败扫描一致（见 PRD“不做”）。

## 回滚

单个提交，不涉及迁移，直接回退即可。
