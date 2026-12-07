// 脚本错误、未处理的 Promise 拒绝与渲染错误。同一个错误每页至多记 5 次，其余只计数（环境快照里给出总数）。

import { onElementError } from "./media";
import { record } from "./recorder";
import { clip, redactUrl, safeJson } from "./redact";

const MAX_SAME_ERROR = 5;
const errorCounts = new Map<string, number>();
let suppressedErrors = 0;

export function suppressedErrorCount(): number {
  return suppressedErrors;
}

function errorFields(error: unknown): { name: string; message: string; stack: string | null } {
  if (error instanceof Error) return { name: error.name, message: clip(error.message, 4096), stack: error.stack ? clip(error.stack, 16 * 1024) : null };
  return { name: "NonError", message: clip(typeof error === "string" ? error : safeJson(error, 4096), 4096), stack: null };
}

/** 同一个错误（类名、消息、调用栈首行）每页至多记 5 次，其余只计数。 */
function recordError(source: string, error: unknown, extra: Record<string, unknown> = {}): void {
  const fields = errorFields(error);
  if (fields.name === "AbortError") return;
  if (/^ResizeObserver loop/.test(fields.message)) return;
  const key = `${source}\n${fields.name}\n${fields.message}\n${fields.stack?.split("\n")[1] ?? ""}`;
  const count = (errorCounts.get(key) ?? 0) + 1;
  errorCounts.set(key, count);
  if (count > MAX_SAME_ERROR) {
    suppressedErrors += 1;
    return;
  }
  record("error", { source, ...fields, ...extra, ...(count === MAX_SAME_ERROR ? { note: "same_error_limit_reached" } : {}) });
}

/** 渲染错误由 React 根的 onCaughtError / onUncaughtError 交来（错误边界接住后不会冒到 window）。 */
export function recordRenderError(error: unknown, componentStack: string | undefined, caught: boolean): void {
  recordError(caught ? "render_caught" : "render_uncaught", error, componentStack ? { component_stack: clip(componentStack, 8 * 1024) } : {});
}

function onWindowError(event: Event): void {
  const target = event.target;
  if (target instanceof Element && target !== document.documentElement) {
    onElementError(target);
    return;
  }
  if (event instanceof ErrorEvent) {
    recordError("window", event.error ?? new Error(event.message), { filename: redactUrl(event.filename), line: event.lineno, column: event.colno });
  }
}

function onRejection(event: PromiseRejectionEvent): void {
  recordError("unhandled_rejection", event.reason);
}

export function installErrors(): () => void {
  window.addEventListener("error", onWindowError, true);
  window.addEventListener("unhandledrejection", onRejection);
  return () => {
    window.removeEventListener("error", onWindowError, true);
    window.removeEventListener("unhandledrejection", onRejection);
  };
}
