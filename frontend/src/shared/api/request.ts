import { recordInvalidResponse } from "../diagnostics";
import { currentLocale } from "../i18n";
import { newRequestId } from "../lib/ids";
import { DecodeError } from "./decode";
import { decodeErrorEnvelope } from "./envelope";
import { ApiError } from "./errors";

/** 界面语言：后端按它选报错与说明的语言，没带时用简体中文。 */
const LOCALE_HEADER = "X-ROOMusic-Locale";

export type ApiPath = `/api/v1/${string}`;

export type ApiRequestSpec = {
  method: "GET" | "POST" | "PUT" | "PATCH" | "DELETE";
  path: ApiPath;
  body?: unknown;
  idempotencyKey?: string | undefined;
  signal?: AbortSignal | undefined;
  /** 页面卸载时仍要发出的请求（输出端的 release）。 */
  keepalive?: boolean;
  /** "required"（默认）的请求得到 401 unauthorized 时通知会话边界；初始化状态、初始化与登录接口用 "none"。 */
  session?: "required" | "none";
};

/** 返回状态码，因为 201（新增）、202/200（扫描开始与取消）带有业务含义。 */
export type ApiResponse<T> = { status: number; data: T };

/** 请求层与会话生命周期之间的唯一接线：由应用启动时注册。 */
export type SessionBoundary = {
  /** 请求发出时读取的会话代次；401 到达时随回调带回，让会话控制器忽略属于旧会话的 401。 */
  currentGeneration: () => number;
  onUnauthorized: (generation: number) => void;
};

let sessionBoundary: SessionBoundary | null = null;

export function setSessionBoundary(boundary: SessionBoundary | null): void {
  sessionBoundary = boundary;
}

/** 请求层与连接状态之间的接线：拿到后端的响应报 "ok"，连不上服务器（含反向代理的网关错误页）报 "network"；取消与离线未发出的请求不报。由应用启动时注册。 */
export type ConnectionReporter = (outcome: "ok" | "network") => void;

let connectionReporter: ConnectionReporter | null = null;

const jsonContentType = /^application\/(?:[\w.+-]+\+)?json\s*(?:;|$)/i;

export function setConnectionReporter(reporter: ConnectionReporter | null): void {
  connectionReporter = reporter;
}

/** 探测服务器：/readyz 不需要登录，后端总是回 JSON（包括数据库未就绪的 503）；反向代理在后端没起来时回的 502/504 页面不是 JSON，算连不上。不经 apiRequest，探测本身不上报。 */
export async function probeServer(): Promise<boolean> {
  try {
    const response = await fetch("/readyz", { cache: "no-store", credentials: "same-origin", signal: AbortSignal.timeout(5_000) });
    return jsonContentType.test(response.headers.get("Content-Type") ?? "");
  } catch {
    return false;
  }
}

/** 应用是否已就绪：/readyz 回 200 且是 JSON。重启期间连不上、反向代理的错误页、数据库未就绪的 503 都算没好（网页恢复等应用重新启动时用）。 */
export async function probeReady(signal: AbortSignal): Promise<boolean> {
  try {
    const response = await fetch("/readyz", { cache: "no-store", credentials: "same-origin", signal });
    return response.ok && jsonContentType.test(response.headers.get("Content-Type") ?? "");
  } catch {
    return false;
  }
}

/** 网关错误（502/503/504）且不是 JSON：响应来自反向代理而不是后端，等同于连不上服务器。后端自己的 503 带错误信封，不在此列。 */
function isGatewayFailure(status: number, contentType: string | null): boolean {
  return (status === 502 || status === 503 || status === 504) && !jsonContentType.test(contentType ?? "");
}

/** 浏览器报告离线时，写请求不发出：结果确定是“没有提交”，不会在恢复后悄悄生效。 */
function offlineFailure(requestId: string): ApiError | null {
  return typeof navigator !== "undefined" && navigator.onLine === false ? new ApiError({ kind: "network", requestId, notSent: true }) : null;
}

/** text：读到的响应体原文，响应不能用时交给诊断记录；notJson：内容类型不是 JSON（例如反向代理返回的 HTML 页）。 */
type JsonBody = { ok: true; value: unknown; text: string } | { ok: false; text: string; notJson: boolean };

function parseJsonBody(text: string, contentType: string | null): JsonBody {
  if (!jsonContentType.test(contentType ?? "")) return { ok: false, text, notJson: true };
  try {
    const value: unknown = JSON.parse(text);
    return { ok: true, value, text };
  } catch {
    return { ok: false, text, notJson: false };
  }
}

async function readJsonBody(response: Response): Promise<JsonBody> {
  return parseJsonBody(await response.text(), response.headers.get("Content-Type"));
}

/** 响应不能用时补一条诊断记录：原因、解码失败的字段路径、响应体开头（是否屏蔽由诊断模块处理）。 */
type ResponseInfo = { method: string; path: string; contentType: string | null };

function invalidResponse(info: ResponseInfo, status: number, requestId: string, body: JsonBody, reason: string, cause?: unknown): ApiError {
  recordInvalidResponse({
    requestId,
    method: info.method,
    path: info.path,
    status,
    contentType: info.contentType,
    reason: cause instanceof Error ? `${reason}: ${cause.message}` : reason,
    decodePath: cause instanceof DecodeError ? cause.path : null,
    body: body.text,
  });
  return new ApiError({ kind: "invalid_response", status, requestId }, cause === undefined ? undefined : { cause });
}

/**
 * 发出 /api/v1 JSON 请求的函数（上传走 apiUpload）：同源、携带 Cookie、不使用浏览器缓存、带客户端请求 ID。
 * 只有 JSON 响应进入解码；失败时抛出携带 ApiFailure 的 ApiError。
 * decode 的第二个参数是成功响应的状态码：同一路径的 200 与 202 形状不同时（播放预检），解码器借它核对状态码与响应体相符；
 * 其余只关心响应体的解码器可以忽略它。
 */
export async function apiRequest<T>(spec: ApiRequestSpec, decode: (input: unknown, status: number) => T): Promise<ApiResponse<T>> {
  const requestId = newRequestId();
  const generation = sessionBoundary?.currentGeneration() ?? 0;

  const headers = new Headers({ Accept: "application/json", "X-Request-ID": requestId, [LOCALE_HEADER]: currentLocale() });
  const init: RequestInit = { method: spec.method, headers, credentials: "same-origin", cache: "no-store" };
  if (spec.signal !== undefined) init.signal = spec.signal;
  if (spec.keepalive === true) init.keepalive = true;
  if (spec.body !== undefined) {
    headers.set("Content-Type", "application/json");
    init.body = JSON.stringify(spec.body);
  }
  if (spec.idempotencyKey !== undefined) headers.set("Idempotency-Key", spec.idempotencyKey);
  if (spec.method !== "GET") {
    const offline = offlineFailure(requestId);
    if (offline !== null) throw offline;
  }

  const failed = (error: unknown) => (spec.signal?.aborted ? new ApiError({ kind: "aborted" }, { cause: error }) : new ApiError({ kind: "network", requestId }, { cause: error }));
  let response: Response;
  try {
    response = await fetch(spec.path, init);
  } catch (error) {
    if (!spec.signal?.aborted) connectionReporter?.("network");
    throw failed(error);
  }
  if (isGatewayFailure(response.status, response.headers.get("Content-Type"))) {
    connectionReporter?.("network");
    throw new ApiError({ kind: "network", requestId });
  }
  connectionReporter?.("ok");

  let body: JsonBody;
  try {
    // 204 没有响应体，202 受理时也可能没有（例如重新巡检）：解码器拿到 null。
    if (response.status === 204 || (response.status === 202 && response.headers.get("Content-Length") === "0")) return { status: response.status, data: decode(null, response.status) };
    body = await readJsonBody(response);
  } catch (error) {
    throw failed(error);
  }

  return settle(response.status, body, requestId, generation, spec.session, decode, { method: spec.method, path: spec.path, contentType: response.headers.get("Content-Type") });
}

/** 拿到响应体之后的共同收尾：错误信封转成 ApiError（401 通知会话边界），成功时解码。 */
function settle<T>(status: number, body: JsonBody, requestId: string, generation: number, session: "required" | "none" | undefined, decode: (input: unknown, status: number) => T, info: ResponseInfo): ApiResponse<T> {
  if (!body.ok) throw invalidResponse(info, status, requestId, body, body.notJson ? "not_json_content_type" : "invalid_json");

  if (status < 200 || status > 299) {
    let envelope: ReturnType<typeof decodeErrorEnvelope>;
    try {
      envelope = decodeErrorEnvelope(body.value);
    } catch (error) {
      throw invalidResponse(info, status, requestId, body, "invalid_error_envelope", error);
    }
    if (status === 401 && envelope.error.code === "unauthorized" && session !== "none") {
      sessionBoundary?.onUnauthorized(generation);
    }
    throw new ApiError(
      {
        kind: "http",
        status,
        code: envelope.error.code,
        message: envelope.error.message,
        requestId: envelope.request_id === "" ? requestId : envelope.request_id,
      },
      { body: body.value },
    );
  }

  try {
    return { status, data: decode(body.value, status) };
  } catch (error) {
    throw invalidResponse(info, status, requestId, body, "decode_failed", error);
  }
}

export type ApiUploadSpec = {
  path: ApiPath;
  /** multipart 表单；Blob 按 application/octet-stream 原样发送（音乐上传的分块）。 */
  form: FormData | Blob;
  /** 默认 POST；替换一份资源（艺人图片）与上传分块用 PUT。 */
  method?: "POST" | "PUT";
  /** 写操作的幂等键（结果不确定后的重试沿用同一个）。 */
  idempotencyKey?: string | undefined;
  signal?: AbortSignal | undefined;
  /** 已发出的比例 0–1；浏览器算不出总长时不回调。 */
  onProgress?: (fraction: number) => void;
};

/**
 * 上传文件（multipart 或原始字节）：与 apiRequest 同源、带 Cookie、带请求 ID，响应同样按错误信封与 decoder 处理。
 * fetch 拿不到上传进度，这里用 XMLHttpRequest；multipart 的 Content-Type 由浏览器连同 boundary 一起生成。
 */
export function apiUpload<T>(spec: ApiUploadSpec, decode: (input: unknown, status: number) => T): Promise<ApiResponse<T>> {
  const requestId = newRequestId();
  const generation = sessionBoundary?.currentGeneration() ?? 0;
  return new Promise((resolve, reject) => {
    if (spec.signal?.aborted) {
      reject(new ApiError({ kind: "aborted" }));
      return;
    }
    const offline = offlineFailure(requestId);
    if (offline !== null) {
      reject(offline);
      return;
    }
    const xhr = new XMLHttpRequest();
    const abort = () => xhr.abort();
    spec.signal?.addEventListener("abort", abort, { once: true });
    const finish = () => spec.signal?.removeEventListener("abort", abort);
    xhr.open(spec.method ?? "POST", spec.path);
    xhr.setRequestHeader("Accept", "application/json");
    xhr.setRequestHeader("X-Request-ID", requestId);
    xhr.setRequestHeader(LOCALE_HEADER, currentLocale());
    if (spec.idempotencyKey !== undefined) xhr.setRequestHeader("Idempotency-Key", spec.idempotencyKey);
    if (spec.form instanceof Blob) xhr.setRequestHeader("Content-Type", "application/octet-stream");
    const { onProgress } = spec;
    if (onProgress !== undefined) {
      xhr.upload.addEventListener("progress", (event) => {
        if (event.lengthComputable && event.total > 0) onProgress(event.loaded / event.total);
      });
    }
    xhr.addEventListener("load", () => {
      finish();
      if (isGatewayFailure(xhr.status, xhr.getResponseHeader("Content-Type"))) {
        connectionReporter?.("network");
        reject(new ApiError({ kind: "network", requestId }));
        return;
      }
      connectionReporter?.("ok");
      if (xhr.status === 204) {
        resolve({ status: 204, data: decode(null, 204) });
        return;
      }
      const body = parseJsonBody(xhr.responseText, xhr.getResponseHeader("Content-Type"));
      try {
        resolve(settle(xhr.status, body, requestId, generation, "required", decode, { method: spec.method ?? "POST", path: spec.path, contentType: xhr.getResponseHeader("Content-Type") }));
      } catch (error) {
        reject(error instanceof Error ? error : new ApiError({ kind: "invalid_response", status: xhr.status, requestId }));
      }
    });
    xhr.addEventListener("error", () => {
      finish();
      connectionReporter?.("network");
      reject(new ApiError({ kind: "network", requestId }));
    });
    xhr.addEventListener("abort", () => {
      finish();
      reject(new ApiError({ kind: "aborted" }));
    });
    xhr.send(spec.form);
  });
}

/**
 * 打开一条长响应（播放区事件流、管家的运行流 text/event-stream）：与 apiRequest 同样同源、带 Cookie、不缓存、带请求 ID。
 * 默认 GET；管家发消息与继续运行用 POST（body 省略时不带请求体）。lastEventId 是 SSE 的 Last-Event-ID 头（管家接回运行时带上收到的最后一个事件序号）。
 * 200 时把响应交给调用方逐块读取；204（管家接回时没有这次运行的事件）同样原样返回，由调用方按状态码处理；
 * 其他状态按错误信封抛出 ApiError，401 unauthorized 同样通知会话边界（带请求发出时的代次）。
 */
export async function apiStream(spec: { path: ApiPath; signal: AbortSignal; method?: "GET" | "POST"; body?: unknown; lastEventId?: string }): Promise<Response> {
  const requestId = newRequestId();
  const generation = sessionBoundary?.currentGeneration() ?? 0;
  const headers = new Headers({ Accept: "text/event-stream", "X-Request-ID": requestId, [LOCALE_HEADER]: currentLocale() });
  if (spec.lastEventId !== undefined) headers.set("Last-Event-ID", spec.lastEventId);
  const init: RequestInit = { method: spec.method ?? "GET", headers, credentials: "same-origin", cache: "no-store", signal: spec.signal };
  if (spec.body !== undefined) {
    headers.set("Content-Type", "application/json");
    init.body = JSON.stringify(spec.body);
  }
  let response: Response;
  try {
    response = await fetch(spec.path, init);
  } catch (error) {
    if (spec.signal.aborted) throw new ApiError({ kind: "aborted" }, { cause: error });
    connectionReporter?.("network");
    throw new ApiError({ kind: "network", requestId }, { cause: error });
  }
  if (isGatewayFailure(response.status, response.headers.get("Content-Type"))) {
    connectionReporter?.("network");
    throw new ApiError({ kind: "network", requestId });
  }
  connectionReporter?.("ok");
  if (response.status === 204 || (response.ok && response.body !== null)) return response;
  const { status } = response;
  let body: JsonBody;
  try {
    body = await readJsonBody(response);
  } catch (error) {
    throw new ApiError({ kind: "network", requestId }, { cause: error });
  }
  const info: ResponseInfo = { method: spec.method ?? "GET", path: spec.path, contentType: response.headers.get("Content-Type") };
  if (response.ok) throw invalidResponse(info, status, requestId, body, "stream_without_body");
  if (!body.ok) throw invalidResponse(info, status, requestId, body, body.notJson ? "not_json_content_type" : "invalid_json");
  let envelope: ReturnType<typeof decodeErrorEnvelope>;
  try {
    envelope = decodeErrorEnvelope(body.value);
  } catch (error) {
    throw invalidResponse(info, status, requestId, body, "invalid_error_envelope", error);
  }
  if (status === 401 && envelope.error.code === "unauthorized") sessionBoundary?.onUnauthorized(generation);
  throw new ApiError({ kind: "http", status, code: envelope.error.code, message: envelope.error.message, requestId: envelope.request_id === "" ? requestId : envelope.request_id });
}
