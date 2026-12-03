/**
 * 请求失败的四种分类：
 * - http：后端返回了合法的错误信封；
 * - invalid_response：收到响应但不能信任（非 JSON、HTML 回落页、信封或 decoder 不合法），结果不进入缓存；
 * - network：没有拿到可用的响应（含反向代理在后端没起来时回的非 JSON 502/503/504）；对写请求来说结果未知，不能当作失败或成功。notSent 表示浏览器离线、请求没有发出，结果是确定的；
 * - aborted：调用方取消。
 */
export type ApiFailure =
  | { kind: "http"; status: number; code: string; message: string; requestId: string }
  | { kind: "invalid_response"; status: number; requestId: string }
  | { kind: "network"; requestId: string; notSent?: true }
  | { kind: "aborted" };

export class ApiError extends Error {
  readonly failure: ApiFailure;
  /**
   * http 失败时整个 JSON 响应体（错误信封与它旁边的字段，例如管家探测失败带回的探测报告）；其他分类为 undefined。
   * 只交给知道这个接口合同的调用方用它自己的解码器读，界面文案仍按错误码选择。
   */
  readonly body: unknown;

  constructor(failure: ApiFailure, options?: ErrorOptions & { body?: unknown }) {
    super(describeForDebug(failure), options);
    this.name = "ApiError";
    this.failure = failure;
    this.body = options?.body;
  }
}

function describeForDebug(failure: ApiFailure): string {
  switch (failure.kind) {
    case "http":
      return `HTTP ${failure.status} ${failure.code}`;
    case "invalid_response":
      return `invalid response (HTTP ${failure.status})`;
    case "network":
      return "network failure";
    case "aborted":
      return "request aborted";
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError;
}

/** 取出 ApiError 携带的分类；不是 ApiError（例如程序错误）时返回 null。 */
export function failureOf(error: unknown): ApiFailure | null {
  return isApiError(error) ? error.failure : null;
}

/** http 失败时的 JSON 响应体（见 ApiError.body）；不是 ApiError 或不是 http 失败时为 undefined。 */
export function errorBodyOf(error: unknown): unknown {
  return isApiError(error) ? error.body : undefined;
}

/** 失败是否是后端返回的指定 HTTP 状态与错误码；code 省略时只比较状态。 */
export function isHttpFailure(failure: ApiFailure | null, status: number, code?: string): boolean {
  return failure?.kind === "http" && failure.status === status && (code === undefined || failure.code === code);
}

/**
 * 写请求失败后，服务端是否可能已经执行了操作：没有拿到可信的响应（网络失败、无效响应），或服务端报告了内部错误（5xx）。
 * 4xx 是明确的拒绝，操作没有执行；aborted 是调用方主动取消，不在此列。
 * 结果不确定时界面不能说“失败了”，要先刷新核对；带幂等键的操作可以用同一个键安全重试。
 */
export function isOutcomeUncertain(failure: ApiFailure | null): boolean {
  switch (failure?.kind) {
    case "network":
      return failure.notSent !== true;
    case "invalid_response":
      return true;
    case "http":
      return failure.status >= 500;
    case "aborted":
    case undefined:
      return false;
  }
}
