// 管家的现场检查：后端经播放事件流下发 diagnostics.probe，本页执行固定的只读检查后回传。
// 不执行任意代码，不发写请求：fetch 检查只允许本站的 GET 与 HEAD（私人接口由后端在下发前拒绝）。检查不在页面上提示，审计记录在后端。

import { newRequestId } from "../lib/ids";
import { consoleEntries } from "./console";
import { probeResultPath } from "./endpoints";
import { currentFrontendBuild, environmentSnapshot, storageSnapshot } from "./environment";
import { liveMediaElements, mediaState } from "./media";
import { pageSnapshot } from "./page-snapshot";
import { currentPageId, recentEvents } from "./recorder";
import { clip, redactBodyText, redactUrl, safeJson, utf8Bytes } from "./redact";

/** 与后端 clientevents/probes.go 的 ProbeChecks 一致。 */
export const PROBE_CHECKS = ["fetch", "page", "cache", "storage", "player", "resources", "console", "environment", "screenshot"] as const;
type ProbeCheck = (typeof PROBE_CHECKS)[number];

type ProbeCommand = {
  probeId: string;
  checks: string[];
  fetch: { method: string; path: string; accept: string | null } | null;
};

const FETCH_BODY_LIMIT = 256 * 1024;
/** 回传结果的字节上限，与后端 clientevents.MaxProbeResult 一致。 */
const RESULT_LIMIT = 1024 * 1024;
const CHECK_LIMIT = 300 * 1024;
const CHECK_TIMEOUT_MS = 15_000;
/** 后端至多等 20 秒（clientevents/probes.go 的 probeWait）；全部检查要在这之前做完并回传，余下的项记为超时。 */
const TOTAL_BUDGET_MS = 17_000;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

/** 由拥有数据的模块登记的检查来源：前端缓存（应用运行时）、播放器（player feature）。 */
type ProbeSource = () => unknown;
const sources = new Map<"cache" | "player", ProbeSource>();

export function registerProbeSource(name: "cache" | "player", source: ProbeSource): () => void {
  sources.set(name, source);
  return () => {
    if (sources.get(name) === source) sources.delete(name);
  };
}

let probeFetch: typeof fetch | null = null;

export function setProbeTransport(original: typeof fetch): void {
  probeFetch = original;
}

function decodeCommand(data: string): ProbeCommand | null {
  let raw: unknown;
  try {
    raw = JSON.parse(data);
  } catch {
    return null;
  }
  if (typeof raw !== "object" || raw === null) return null;
  const value = raw as Record<string, unknown>;
  if (typeof value.probe_id !== "string" || !UUID.test(value.probe_id) || !Array.isArray(value.checks)) return null;
  const checks = value.checks.filter((item): item is string => typeof item === "string");
  let fetchSpec: ProbeCommand["fetch"] = null;
  if (typeof value.fetch === "object" && value.fetch !== null) {
    const spec = value.fetch as Record<string, unknown>;
    if (typeof spec.method === "string" && typeof spec.path === "string") fetchSpec = { method: spec.method, path: spec.path, accept: typeof spec.accept === "string" ? spec.accept : null };
  }
  return { probeId: value.probe_id, checks, fetch: fetchSpec };
}

/** 超时的原因：单项超过 15 秒，或全部检查的总时限用完（记为 deadline，与没来得及开始的项一致）。 */
class CheckTimeout extends Error {
  constructor(readonly deadline: boolean, ms: number) {
    super(`timeout after ${ms} ms`);
  }
}

function withTimeout<T>(promise: Promise<T>, ms: number, deadline: boolean): Promise<T> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new CheckTimeout(deadline, ms)), ms);
    promise.then(
      (value) => {
        clearTimeout(timer);
        resolve(value);
      },
      (error: unknown) => {
        clearTimeout(timer);
        reject(error instanceof Error ? error : new Error(String(error)));
      },
    );
  });
}

/** 只允许本站路径：以 / 开头、不以 // 开头、解析后同源。 */
function sameOriginPath(path: string): string | null {
  if (!path.startsWith("/") || path.startsWith("//") || path.length > 2048) return null;
  try {
    const url = new URL(path, location.origin);
    return url.origin === location.origin ? `${url.pathname}${url.search}` : null;
  } catch {
    return null;
  }
}

// 结果字段 path、final_url、body 由后端 clientevents/privacy.go 的 maskPrivateFetch 按名字处理，改名时两边一起改。
async function runFetch(spec: ProbeCommand["fetch"]): Promise<unknown> {
  if (spec === null) return { error: "missing_fetch_spec" };
  const method = spec.method.toUpperCase();
  if (method !== "GET" && method !== "HEAD") return { error: "method_not_allowed" };
  const path = sameOriginPath(spec.path);
  if (path === null) return { error: "path_not_allowed" };
  const requestId = newRequestId();
  const headers = new Headers({ "X-Request-ID": requestId });
  if (spec.accept !== null) headers.set("Accept", spec.accept);
  const started = performance.now();
  // 经页面已包装的 fetch 发出：这次请求本身也进记录，排查时能按请求 ID 对上。
  const response = await fetch(path, { method, headers, credentials: "same-origin", cache: "no-store", redirect: "follow", signal: AbortSignal.timeout(CHECK_TIMEOUT_MS) });
  const responseHeaders: Record<string, string> = {};
  response.headers.forEach((value, key) => {
    if (key.toLowerCase() !== "set-cookie") responseHeaders[key] = value;
  });
  const result: Record<string, unknown> = {
    request_id: requestId,
    method,
    path: redactUrl(path),
    status: response.status,
    status_text: response.statusText,
    redirected: response.redirected,
    final_url: redactUrl(response.url),
    response_type: response.type,
    headers: responseHeaders,
    content_type: response.headers.get("Content-Type"),
    duration_ms: Math.round(performance.now() - started),
    service_worker_controlled: navigator.serviceWorker?.controller != null,
  };
  if (method === "HEAD") return result;
  const contentType = response.headers.get("Content-Type") ?? "";
  if (/^(audio|video|image|font)\/|octet-stream/i.test(contentType)) {
    const blob = await response.blob();
    result.body = { omitted: "binary", bytes: blob.size };
    return result;
  }
  const text = await response.text();
  const { text: body, truncated } = redactBodyText(text, FETCH_BODY_LIMIT);
  result.body = { text: body, truncated, bytes: text.length };
  return result;
}

/** 来源给出的状态可能含 Map、Set：先转成普通 JSON 值（过大时只给开头）。 */
function plain(value: unknown): unknown {
  const text = safeJson(value, CHECK_LIMIT);
  try {
    return JSON.parse(text) as unknown;
  } catch {
    return { truncated: true, preview: text };
  }
}

function playerSnapshot(): unknown {
  const source = sources.get("player");
  return { player: source === undefined ? null : plain(source()), media_elements: liveMediaElements().map(mediaState) };
}

function resourcesSnapshot(): unknown {
  const map = (entry: PerformanceEntry) => {
    const json = entry.toJSON() as Record<string, unknown>;
    return { ...json, name: redactUrl(entry.name) };
  };
  const resources = performance.getEntriesByType("resource");
  return {
    navigation: performance.getEntriesByType("navigation").map(map),
    resources: resources.slice(-1000).map(map),
    total_resources: resources.length,
  };
}

function consoleSnapshot(): unknown {
  return { console: consoleEntries(), recent_events: recentEvents().slice(-100) };
}

/** 单项结果超过字节上限时只给开头，标明截短。 */
function bounded(value: unknown, limit: number): unknown {
  const text = JSON.stringify(value) ?? "null";
  const bytes = utf8Bytes(text);
  if (bytes <= limit) return value;
  // 按最坏情况每个字符 3 字节截取，保证截短后不超过上限。
  return { truncated: true, bytes, preview: clip(text, Math.floor((limit - 200) / 3)) };
}

async function runCheck(check: ProbeCheck, command: ProbeCommand): Promise<unknown> {
  switch (check) {
    case "fetch":
      return runFetch(command.fetch);
    case "page":
      return pageSnapshot();
    case "cache": {
      const source = sources.get("cache");
      return source === undefined ? { error: "unavailable" } : plain(source());
    }
    case "storage":
      return storageSnapshot();
    case "player":
      return playerSnapshot();
    case "resources":
      return resourcesSnapshot();
    case "console":
      return consoleSnapshot();
    case "environment":
      return environmentSnapshot(currentFrontendBuild());
    case "screenshot":
      return null;
  }
}

async function execute(command: ProbeCommand): Promise<void> {
  const results: Record<string, unknown> = {};
  let screenshot: { blob: Blob; width: number; height: number } | null = null;
  const started = performance.now();
  for (const name of command.checks) {
    if (!(PROBE_CHECKS as readonly string[]).includes(name)) {
      results[name] = { error: "unsupported_check" };
      continue;
    }
    const check = name as ProbeCheck;
    const remaining = TOTAL_BUDGET_MS - (performance.now() - started);
    if (remaining <= 0) {
      results[check] = { error: "deadline" };
      continue;
    }
    const timeout = Math.min(CHECK_TIMEOUT_MS, remaining);
    const limitedByDeadline = remaining < CHECK_TIMEOUT_MS;
    try {
      if (check === "screenshot") {
        const { captureViewport } = await import("./screenshot");
        screenshot = await withTimeout(captureViewport(), timeout, limitedByDeadline);
        results.screenshot = { width: screenshot.width, height: screenshot.height, bytes: screenshot.blob.size };
      } else {
        results[check] = bounded(await withTimeout(Promise.resolve(runCheck(check, command)), timeout, limitedByDeadline), CHECK_LIMIT);
      }
    } catch (error) {
      results[check] = error instanceof CheckTimeout && error.deadline ? { error: "deadline" } : { error: clip(error instanceof Error ? `${error.name}: ${error.message}` : String(error), 1024) };
    }
  }
  let json = JSON.stringify({ page_id: currentPageId(), results });
  if (utf8Bytes(json) > RESULT_LIMIT) {
    // 总量超限：从最大的项开始换成截短说明，直到放得下。
    const entries = Object.entries(results).sort((a, b) => utf8Bytes(JSON.stringify(b[1])) - utf8Bytes(JSON.stringify(a[1])));
    for (const [key, value] of entries) {
      results[key] = bounded(value, 64 * 1024);
      json = JSON.stringify({ page_id: currentPageId(), results });
      if (utf8Bytes(json) <= RESULT_LIMIT) break;
    }
  }
  const form = new FormData();
  form.append("result", new Blob([json], { type: "application/json" }), "result.json");
  if (screenshot !== null) form.append("screenshot", screenshot.blob, "screenshot.jpg");
  await (probeFetch ?? fetch)(probeResultPath(command.probeId), { method: "POST", credentials: "same-origin", cache: "no-store", body: form }).catch(() => undefined);
}

/** 事件流收到 diagnostics.probe 时调用；格式不对的指令忽略。 */
export function handleProbeCommand(data: string): void {
  const command = decodeCommand(data);
  if (command === null || currentPageId() === null) return;
  void execute(command);
}
