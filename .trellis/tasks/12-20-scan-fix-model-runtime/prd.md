# 整理模型运行：修正 400 拆单项、短重试、额度与冷却

父任务：../12-20-scan-fixes/prd.md。通用约定：../12-20-scan-fixes/agent-guide.md。行号基于扫描基线，动手前重新核对。

## 需求

### R1 修正批次遇普通 HTTP 400 时整个模型停摆（高）

- 位置：
  - provider 的 BackgroundClass 把普通 400 归为 request_rejected，例如国内服务商的内容风控。
  - `curation/model/correction.go:89-94` 把 request_rejected 改成 configuration，直接 SetModelFailure，在 95-105 行的拆批逻辑之前就返回了。
- 后果：
  - 整个模型段停止：识别判断、简介、艺人联网全停。
  - 手动重试后又先领到同一批，形成循环：correction_scopes.go 按 directory_key 排序，释放时不改 attempts。
- 要求，按 `curation-contracts.md` 约 478 行与 ADR 0009 §6.1：
  - 整批 400 先拆成单项重发；
  - 单项仍被拒，只搁置该项；
  - 连续十项相同的拒绝，才转为 configuration 失败。
- 手动重试不能陷入“领同一批、再整体停摆”的循环。

### R8 修正请求没有短重试

- 位置：
  - `steward/httpapi/fill_trial.go:104` 用 SingleAttempt；
  - `app/fill_trial.go:640` 丢弃了 retry 与 after。
- 后果：一次 429 或 503 就让全局进入 temporary 暂停（5–180 秒），并截停其他在途会话。
- 要求：按 curation-contracts.md 约 476 行“单步短重试”，与只读试填、会话路径用同一套重试策略和同一个重试实现。

### L6 日余量压低输出上限后，截断被当成 output_limit 永久搁置

- 现象：
  - 日余量不足时调小了 MaxOutputTokens，模型输出因此截断，被归为 output_limit，单个范围永久搁置。
  - max_output_tokens 默认为空，调高额度或到次日都不会重开。
- 要求：上限是因额度压低的，截断算额度不足，延后到额度恢复，不算 output_limit。只有配置的上限导致的截断才按 output_limit 处理。

### L7 调高日额度后，已延到次日的项不恢复

- 位置：`settings.go` 约 296 行。
- 要求：日额度调高后，因额度延后的项立即可以再领取。

### L9 模型探测在持锁事务里发网络请求

- 位置：`steward/httpapi/probe.go`、`steward/provider/probe.go`，约 39 行、69-84 行。
- 现象：
  - 探测在持有设置行锁的事务里发最长 1 分钟的网络请求。
  - 成员可以并发 32 次，占满连接池（上限 32）。
- 要求：
  - 网络请求放在事务外，结果用短事务写入；
  - 同一时刻的探测要合并或限并发，不能占满连接池。

### L10 日额度不给在途请求预留

- 现象：并发时可超支，约为（并发数 − 1）× 余量。
- 要求：发请求前按预估预留额度，返回后按实际用量结算；预留不足就不发。

### L11 进程内模型冷却时长与 ADR 不一致，手动重试不清冷却

- 位置：`curation/model/scheduler.go` 约 824 行，冷却最长 10 分钟；ADR 0009 写的是 3 分钟。
- 要求：
  - 用 `git log -L` 或 blame 查这段代码和 ADR 的修改历史，再选一边对齐：
    - 代码是后来有意改长的，提交说明里有理由，就改 ADR；
    - 否则按 ADR 改代码。
  - 手动重试要清除该模型的冷却。

## 范围

- 允许改：
  - `backend/internal/curation/model/`
  - `backend/internal/steward/httpapi/` 里的 fill_trial 与 probe 相关文件
  - `backend/internal/steward/provider/`
  - `backend/internal/app/` 里的 fill_trial 相关文件
  - curation 设置与额度相关文件
  - 对应的 .trellis/spec 文件与 ADR 0009
- 不改：
  - `curation/correction_scopes.go`、`correction_write.go`、`fill_verify.go`、`issue_unverified.go`。它们属于 scan-fix-curation-values。
  - R1 若确实需要改 correction_scopes.go，只做最小改动，并在报告里单列。

## 验收

- [ ] 整批 400：拆成单项重发；单项被拒只搁置该项，其余项照常完成；连续十项相同拒绝才转 configuration。
- [ ] 一次 429 或 503 先按短重试策略重试，重试用尽才进入全局 temporary 暂停。
- [ ] 额度压低的上限导致截断时延后处理，不搁置；额度调高后，延后项立即可以领取。
- [ ] 探测期间不持有事务和行锁；并发探测不会占满连接池。
- [ ] 在途请求预留额度，并发不超支。
- [ ] 冷却时长与 ADR 一致，手动重试清除冷却。
- [ ] 规范与 ADR 与代码一致。
