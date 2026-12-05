# Error Handling

## Status And Goals

当前 Go 实现使用标准 error wrapping，并在 REST 边界输出稳定错误 envelope。
Core 0 的错误语义跨 domain、application、adapter、REST、日志和前端保持一致；
新增错误必须沿用分类码与 `errors.Is`/`errors.As` 语义。

Errors must preserve enough cause for operators while exposing only safe,
actionable information to users.

## Application Error Taxonomy

Use a narrow classified error at the application boundary. Feature-specific
codes may refine these classes without changing their HTTP meaning.

| Class / example code | HTTP | Meaning |
| --- | ---: | --- |
| `bad_request` | 400 | Malformed JSON, unsupported encoding, or invalid request shape |
| `validation_failed` | 422 | Decoded input violates a domain constraint |
| `unauthenticated` | 401 | No valid active session |
| `permission_denied` | 403 | Authenticated actor lacks authority |
| `approval_required`, `review_required`, `capability_denied` | 403 | The selected mode has not satisfied its approval or tool policy |
| `not_found` | 404 | Authorized resource is absent |
| `method_not_allowed` | 405 | 已注册的 `/api/` 路径不支持该方法；响应带 `Allow` 头列出支持的方法 |
| `revision_conflict`, `idempotency_conflict`, `exclusion_limit`, `scan_running`, `path_already_registered`, `setup_closed`, `issue_changed`, `claim_changed`, `not_claimable` | 409 | 当前状态与命令冲突（`issue_changed`：核对时问题已不是页面看到的样子，见[核对合同](./issue-review-contracts.md)；`claim_changed`、`not_claimable`：认领的预览已过期、旧版本不需要认领，见[认领合同](./claim-contracts.md)） |
| `precondition_failed` | 412 | Explicit request precondition no longer holds |
| `too_many_attempts` | 429 | 同一账号或来源的尝试过多，稍后再试；带 `Retry-After`，不表示会话失效 |
| `unavailable`, `review_unavailable` | 503 | A required dependency or Steward reviewer is temporarily unavailable |
| `internal` | 500 | Unexpected implementation or infrastructure failure |

Path traversal, an out-of-root resolved target, and forbidden symlink behavior
are safe validation failures with stable codes, but responses must not disclose
the allowed host paths. Unsupported audio files encountered during scanning are
persisted scan diagnostics, not reasons to fail the entire REST request.

`exclusion_limit` 表示每个登记根已有 100 条排除项，返回 `409` / “不扫描的文件夹太多了”；重复添加已有项仍返回 200，不占新名额。

目录改路径 `POST /api/v1/library-roots/{id}/relocate` 的完整校验矩阵见[校验矩阵与测试](./library-scan-checks.md)，幂等及恢复规则见[目录与扫描流程合同](./library-scan-contracts.md)。新增错误：

- `scan_running`：`409` / “正在扫描，稍后再试”，表示改路径事务未取得扫描协调锁；不写操作记录、不占用幂等键。
- `path_already_registered`：`409` / “这个文件夹已经添加过了”，包括其他停用根占用新路径；不回显冲突路径。当前根的同路径请求不属于该错误。
- 改路径 `ValidatePath` 失败统一为 `400 invalid_library_path` / “目录不在允许的音乐根目录内”，与新增目录一致；不进入幂等流程，不回显排除列表或操作系统错误。
- 并发 `StartScan` 因改路径持锁而无法取得锁且读不到活动扫描时，仍为 `503 scan_coordination_unavailable`，不能与改路径入口的 `409 scan_running` 混用。

改路径操作记录的绝对路径仅保存在库内 `before_state` / `after_state`，成功响应、回放响应、操作记录列表及错误均不得返回；下文目录浏览的管理员成功响应例外不扩展到改路径接口。

管理员[目录浏览](./library-folder-contracts.md)的路径类失败统一为 `400 invalid_library_path` / “打不开这个文件夹”；
成功响应才允许向管理员返回允许范围内的绝对路径。

For future Music Steward operations, approval and execution failures remain
distinct. `approval_required` means Assistant mode still needs the current
user's explicit decision. `review_required` means Steward has no valid review
bound to the current proposal. `review_unavailable` fails Steward closed and
must never cause an automatic fallback to Operator mode. `capability_denied`
means the registered tool policy rejects the mode or principal; changing model
output cannot grant that capability.

## REST Error Contract

请求头 `X-ROOMusic-Locale` 接受 `zh-CN` 和 `en`；缺省或未知值按简体中文处理。
分类报错传递 `i18n.Text`（`i18n.T("中文", "English")`），由 `httpserver.WriteError` 或 `WriteErrorDetails` 根据请求上下文选出 `error.message` 字符串。完整规则见 [后端多语言合同](./i18n-contracts.md)。

Planned versioned REST shape:

```json
{
  "error": {
    "code": "revision_conflict",
    "message": "The library root changed. Refresh and try again.",
    "request_id": "req_...",
    "details": {
      "current_revision": 8
    }
  }
}
```

- `code` is stable and machine-readable.
- `message` is safe for display and must not contain SQL, stack traces, secrets,
  token material, or absolute server paths.
- `request_id` correlates the response to structured logs.
- `details` is optional, code-specific, bounded, and safe for the caller's role.
- The frontend branches on `code`, never on English message text.
- Unknown and unclassified errors map to `internal`; do not leak their cause.

One transport-level mapper owns application-class-to-status conversion and the
wire envelope. Individual handlers may add feature-specific safe details but do
not reinvent the envelope.

## Propagation Pattern

1. Adapters translate driver/provider failures into typed causes while preserving
   the wrapped original for internal diagnosis.
2. Application services add operation context and classify the failure at the
   owning boundary.
3. Transport maps the class once and writes the response.
4. Request middleware logs the final failure once with correlation fields.

Expected business failures such as stale revision, disabled root, missing
resource, or invalid credentials are not automatically error-level logs. An
unexpected PostgreSQL failure is logged at the request/job boundary, not at
every return site.

Planned Go shape:

```go
root, err := roots.Find(ctx, id)
if err != nil {
    return Result{}, fmt.Errorf("load library root: %w", err)
}
if root.Revision != expected {
    return Result{}, NewConflict("revision_conflict")
}
```

The exact constructor is selected with the backend scaffold; the important
contract is classification plus wrapped cause, not a specific error package.

## Async And Scan Failures

A scan run has explicit pending/running/succeeded/failed/canceled/incomplete
states. Per-file parse failures and skipped formats are bounded diagnostics
linked to the scan run. They must not disappear into logs or silently become a
successful observation.

Only a complete successful run may perform negative reconciliation. Failure
handling must leave prior source availability unchanged and commit the run's
outcome/diagnostics safely.

Context cancellation propagates promptly. User cancellation is represented as a
scan state, not reported as an internal server failure. A disconnected HTTP
client does not justify abandoning a separately accepted durable operation
unless the operation contract explicitly says so.

## Security Behavior

Authentication messages remain non-enumerating where account existence is
sensitive. Authorization is checked before returning protected resource details.
Setup closure and session revocation are server-side state checks on every
relevant request.

Panic recovery at the outer process/request boundary emits a generic 500 and a
correlated internal log. Domain or adapter code must not use panic for ordinary
bad input or environmental failure.

## Anti-Patterns

- Returning `err.Error()` directly in JSON.
- Comparing error strings or frontend message text.
- Mapping every database constraint failure to 500.
- Logging the same error in repository, service, handler, and middleware.
- Catching an error, logging it, and returning success or an empty result.
- Treating incomplete scan output as a complete scan.
- Including absolute music paths in ordinary-user errors.

See [Logging Guidelines](./logging-guidelines.md), [Database Guidelines](./database-guidelines.md),
and the Core 0 PRD（本机归档 `.trellis/tasks/archive/2026-09/08-31-roomusic-core-0-rebuild/prd.md`）.
