// 请求的统一拦截：包装 window.fetch 与 XMLHttpRequest，所有请求（接口、事件流、上传、封面以外经脚本发出的请求）都在这里记录，
// 不在各功能里埋点。成功的请求只进合并计数；失败的（网络错误、4xx、5xx）逐条记录响应头与响应体开头。
// 状态码正常、内容却不能用（不是 JSON、解码失败）只有请求层知道，由它调用 recordInvalidResponse 记一条，带原因与响应体开头。

import { record, recordSummary } from "./recorder";
import { clip, pathOf, redactBodyText, redactUrl } from "./redact";

const RESPONSE_BODY_LIMIT = 64 * 1024;
const REQUEST_BODY_LIMIT = 16 * 1024;
const FRONTEND_HEADER = "X-RooMusic-Frontend";

type NetworkHooks = {
  /** 收到后端给出的当前前端产物名（X-RooMusic-Frontend）。 */
  onFrontendHeader: (value: string) => void;
  /** 不记录的地址（诊断上传与探测回传本身）。 */
  skip: (path: string) => boolean;
};

let hooks: NetworkHooks | null = null;

function isApiPath(path: string): boolean {
  return path.startsWith("/api/");
}

function headersObject(headers: Headers): Record<string, string> {
  const result: Record<string, string> = {};
  headers.forEach((value, key) => {
    if (key.toLowerCase() === "set-cookie") return;
    result[key] = clip(value, 2048);
  });
  return result;
}

/** 请求头只记与排查有关、不含凭据的几项。 */
function requestHeaderSummary(headers: Headers): Record<string, string> {
  const result: Record<string, string> = {};
  for (const name of ["accept", "content-type", "x-request-id", "idempotency-key", "last-event-id", "x-roomusic-locale"]) {
    const value = headers.get(name);
    if (value !== null) result[name] = clip(value, 256);
  }
  return result;
}

function describeRequestBody(body: unknown): Record<string, unknown> | null {
  if (body === undefined || body === null) return null;
  if (typeof body === "string") {
    const { text, truncated } = redactBodyText(body, REQUEST_BODY_LIMIT);
    return { text, truncated, bytes: body.length };
  }
  if (typeof FormData !== "undefined" && body instanceof FormData) {
    const fields: Record<string, string> = {};
    body.forEach((value, key) => {
      fields[key] = typeof value === "string" ? "[text]" : `[file ${value.type || "unknown"} ${value.size} bytes]`;
    });
    return { form: fields };
  }
  if (typeof Blob !== "undefined" && body instanceof Blob) return { blob: body.type || "unknown", bytes: body.size };
  if (body instanceof ArrayBuffer) return { bytes: body.byteLength };
  if (ArrayBuffer.isView(body)) return { bytes: body.byteLength };
  if (body instanceof URLSearchParams) return { text: redactUrl(`?${body.toString()}`).slice(1) };
  return { type: Object.prototype.toString.call(body) };
}

/** 读响应体开头（不读完整个大响应）。 */
async function readHead(response: Response, limit: number): Promise<{ text: string; truncated: boolean; bytes: number }> {
  if (response.body === null) return { text: "", truncated: false, bytes: 0 };
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let text = "";
  let bytes = 0;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) break;
    bytes += value.byteLength;
    text += decoder.decode(value, { stream: true });
    if (text.length >= limit) {
      void reader.cancel();
      return { text: text.slice(0, limit), truncated: true, bytes };
    }
  }
  text += decoder.decode();
  return { text, truncated: false, bytes };
}

function isFailure(status: number): boolean {
  return status === 0 || status >= 400;
}

function noteFrontendHeader(path: string, headers: Headers): void {
  if (!isApiPath(path)) return;
  const value = headers.get(FRONTEND_HEADER);
  if (value !== null) hooks?.onFrontendHeader(value);
}

/** 流式响应（事件流、管家运行流）：包一层读取，记录打开、结束与出错，内容原样交给调用方。 */
function trackStream(response: Response, base: Record<string, unknown>, requestId: string | null): Response {
  if (response.body === null) return response;
  const opened = performance.now();
  record("stream", { ...base, phase: "open" }, { requestId, status: response.status });
  const source = response.body.getReader();
  let chunks = 0;
  let bytes = 0;
  const finish = (phase: string, error?: unknown) => {
    record("stream", { ...base, phase, duration_ms: Math.round(performance.now() - opened), chunks, bytes, ...(error === undefined ? {} : { error: clip(String(error), 1024) }) }, { requestId, status: response.status });
  };
  const body = new ReadableStream<Uint8Array>({
    async pull(controller) {
      try {
        const { done, value } = await source.read();
        if (done) {
          finish("closed");
          controller.close();
          return;
        }
        chunks += 1;
        bytes += value.byteLength;
        controller.enqueue(value);
      } catch (error) {
        finish(error instanceof DOMException && error.name === "AbortError" ? "aborted" : "error", error);
        controller.error(error);
      }
    },
    cancel(reason) {
      finish("cancelled");
      return source.cancel(reason);
    },
  });
  const tracked = new Response(body, { status: response.status, statusText: response.statusText, headers: response.headers });
  // 新 Response 没有原来的 url 与 redirected，补成同样的只读值。
  Object.defineProperty(tracked, "url", { value: response.url });
  Object.defineProperty(tracked, "redirected", { value: response.redirected });
  return tracked;
}

function instrumentFetch(original: typeof fetch): typeof fetch {
  return async function diagnosticsFetch(input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
    const request = input instanceof Request ? input : null;
    const url = request?.url ?? (input instanceof URL ? input.toString() : String(input));
    const path = pathOf(url);
    if (hooks === null || hooks.skip(path)) return original(input, init);
    const method = (init?.method ?? request?.method ?? "GET").toUpperCase();
    const headers = new Headers(init?.headers ?? request?.headers);
    const requestId = headers.get("X-Request-ID");
    const started = performance.now();
    const base = { method, url: redactUrl(url), request_headers: requestHeaderSummary(headers) };
    let response: Response;
    try {
      response = await original(input, init);
    } catch (error) {
      const aborted = (error instanceof DOMException && error.name === "AbortError") || init?.signal?.aborted === true || request?.signal.aborted === true;
      if (aborted) {
        recordSummary({ method, url, status: 0, outcome: "aborted", durationMs: Math.round(performance.now() - started), bytes: 0 });
      } else {
        record("request", { ...base, outcome: "network_error", error: clip(String(error), 1024), duration_ms: Math.round(performance.now() - started), request_body: describeRequestBody(init?.body), online: navigator.onLine }, { requestId, status: 0 });
      }
      throw error;
    }
    const durationMs = Math.round(performance.now() - started);
    noteFrontendHeader(path, response.headers);
    const contentType = response.headers.get("Content-Type") ?? "";
    const responseRequestId = response.headers.get("X-Request-ID") ?? requestId;
    if (/^text\/event-stream/i.test(contentType) && response.ok) return trackStream(response, { ...base, duration_ms: durationMs }, responseRequestId);
    if (!isFailure(response.status)) {
      recordSummary({ method, url, status: response.status, outcome: "ok", durationMs, bytes: Number(response.headers.get("Content-Length") ?? 0) });
      return response;
    }
    const failure: Record<string, unknown> = {
      ...base,
      outcome: "failed",
      duration_ms: durationMs,
      status_text: response.statusText,
      redirected: response.redirected,
      final_url: redactUrl(response.url),
      response_type: response.type,
      response_headers: headersObject(response.headers),
      request_body: describeRequestBody(init?.body),
    };
    // 读克隆的响应体，不影响调用方；读完再记录，失败记录里带上开头的内容。
    void readHead(response.clone(), RESPONSE_BODY_LIMIT)
      .then((head) => {
        const { text, truncated } = redactBodyText(head.text, RESPONSE_BODY_LIMIT);
        failure.response_body = { text, truncated, bytes: head.bytes };
      })
      .catch((error: unknown) => {
        failure.response_body = { error: clip(String(error), 512) };
      })
      .finally(() => record("request", failure, { requestId: responseRequestId, status: response.status }));
    return response;
  };
}

type XhrMeta = { method: string; url: string; headers: Headers; started: number; body: unknown };
const xhrMeta = new WeakMap<XMLHttpRequest, XhrMeta>();

function xhrResponseHeaders(xhr: XMLHttpRequest): Headers {
  const headers = new Headers();
  for (const line of xhr.getAllResponseHeaders().trim().split(/[\r\n]+/)) {
    const index = line.indexOf(":");
    if (index <= 0) continue;
    try {
      headers.append(line.slice(0, index).trim(), line.slice(index + 1).trim());
    } catch {
      // 不合法的头名：跳过。
    }
  }
  return headers;
}

function onXhrEnd(xhr: XMLHttpRequest, outcome: "load" | "error" | "abort" | "timeout"): void {
  const meta = xhrMeta.get(xhr);
  if (meta === undefined) return;
  xhrMeta.delete(xhr);
  const path = pathOf(meta.url);
  const durationMs = Math.round(performance.now() - meta.started);
  const requestId = meta.headers.get("X-Request-ID");
  if (outcome === "abort") {
    recordSummary({ method: meta.method, url: meta.url, status: 0, outcome: "aborted", durationMs, bytes: 0 });
    return;
  }
  const base = { method: meta.method, url: redactUrl(meta.url), request_headers: requestHeaderSummary(meta.headers), transport: "xhr", duration_ms: durationMs };
  if (outcome !== "load") {
    record("request", { ...base, outcome: outcome === "timeout" ? "timeout" : "network_error", request_body: describeRequestBody(meta.body), online: navigator.onLine }, { requestId, status: 0 });
    return;
  }
  const headers = xhrResponseHeaders(xhr);
  noteFrontendHeader(path, headers);
  if (!isFailure(xhr.status)) {
    recordSummary({ method: meta.method, url: meta.url, status: xhr.status, outcome: "ok", durationMs, bytes: Number(headers.get("Content-Length") ?? 0) });
    return;
  }
  let responseBody: Record<string, unknown>;
  if (xhr.responseType === "" || xhr.responseType === "text") responseBody = redactBodyText(xhr.responseText, RESPONSE_BODY_LIMIT);
  else responseBody = { omitted: `response_type_${xhr.responseType}` };
  record(
    "request",
    { ...base, outcome: "failed", status_text: xhr.statusText, final_url: redactUrl(xhr.responseURL), response_headers: headersObject(headers), request_body: describeRequestBody(meta.body), response_body: responseBody },
    { requestId: headers.get("X-Request-ID") ?? requestId, status: xhr.status },
  );
}

function instrumentXhr(): () => void {
  const proto = XMLHttpRequest.prototype;
  const originalOpen = proto.open;
  const originalSend = proto.send;
  const originalSetHeader = proto.setRequestHeader;
  proto.open = function open(this: XMLHttpRequest, method: string, url: string | URL, ...rest: unknown[]) {
    const target = url.toString();
    if (hooks !== null && !hooks.skip(pathOf(target))) xhrMeta.set(this, { method: method.toUpperCase(), url: target, headers: new Headers(), started: 0, body: undefined });
    return (originalOpen as (...args: unknown[]) => void).call(this, method, url, ...rest);
  } as typeof proto.open;
  proto.setRequestHeader = function setRequestHeader(this: XMLHttpRequest, name: string, value: string) {
    try {
      xhrMeta.get(this)?.headers.set(name, value);
    } catch {
      // 不合法的头名由浏览器在原方法里报错。
    }
    return originalSetHeader.call(this, name, value);
  };
  proto.send = function send(this: XMLHttpRequest, body?: Document | XMLHttpRequestBodyInit | null) {
    const meta = xhrMeta.get(this);
    if (meta !== undefined) {
      meta.started = performance.now();
      meta.body = body;
      this.addEventListener("load", () => onXhrEnd(this, "load"), { once: true });
      this.addEventListener("error", () => onXhrEnd(this, "error"), { once: true });
      this.addEventListener("abort", () => onXhrEnd(this, "abort"), { once: true });
      this.addEventListener("timeout", () => onXhrEnd(this, "timeout"), { once: true });
    }
    return originalSend.call(this, body);
  };
  return () => {
    proto.open = originalOpen;
    proto.send = originalSend;
    proto.setRequestHeader = originalSetHeader;
  };
}

/** 装上拦截，返回未包装的 fetch（诊断上传与探测回传用）与卸载函数。 */
export function installNetwork(next: NetworkHooks): { originalFetch: typeof fetch; uninstall: () => void } {
  hooks = next;
  const originalFetch = window.fetch.bind(window);
  window.fetch = instrumentFetch(originalFetch);
  const restoreXhr = typeof XMLHttpRequest === "undefined" ? () => undefined : instrumentXhr();
  return {
    originalFetch,
    uninstall: () => {
      window.fetch = originalFetch;
      restoreXhr();
      hooks = null;
    },
  };
}

/** 接口响应状态正常、内容却不能用（不是 JSON、错误信封不合格、解码失败）：由请求层交来，记在同一个请求 ID 上。 */
export function recordInvalidResponse(detail: { requestId: string; method: string; path: string; status: number; contentType: string | null; reason: string; decodePath: string | null; body: string | null }): void {
  record(
    "request",
    {
      outcome: "invalid_response",
      method: detail.method,
      url: redactUrl(detail.path),
      content_type: detail.contentType,
      reason: clip(detail.reason, 2048),
      decode_path: detail.decodePath,
      ...(detail.body === null ? {} : { response_body: redactBodyText(detail.body, RESPONSE_BODY_LIMIT) }),
    },
    { requestId: detail.requestId, status: detail.status },
  );
}
