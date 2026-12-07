// 诊断记录的缓冲与上传（合同见 .trellis/spec/backend/diagnostics-contracts.md 的“浏览器诊断事件”）。
// 采集器只调用 record()；本模块负责：成功请求按 60 秒窗口合并、待上传队列与上限、定时与页面隐藏时上传、
// 未登录时缓存到 sessionStorage 并在登录后补传、退出登录时丢弃登录期间未传完的记录（不归到下一个登录的人名下）。

import { newPageId } from "../lib/ids";
import { CLIENT_EVENTS_PATH } from "./endpoints";
import { clip, pathOf, utf8Bytes } from "./redact";

export type DiagnosticKind = "request" | "request_summary" | "stream" | "error" | "console" | "resource" | "media" | "action" | "notice" | "environment" | "dropped";

export type DiagnosticEvent = {
  occurred_at: string;
  kind: DiagnosticKind;
  route: string;
  request_id: string | null;
  status: number | null;
  data: Record<string, unknown>;
};

export type PageInfo = {
  page_id: string;
  started_at: string;
  frontend_build: string;
  user_agent: string;
  origin: string;
  environment: Record<string, unknown>;
};

type StoredBatch = { page: PageInfo; events: DiagnosticEvent[] };

const STORAGE_KEY = "roomusic.diagnostics.pending";
const FLUSH_INTERVAL_MS = 15_000;
const SUMMARY_WINDOW_MS = 60_000;
const MAX_PENDING = 2_000;
const MAX_STORED = 500;
const BATCH_EVENTS = 200;
// 以下按 UTF-8 字节计，与后端 clientevents 的上限对应：单批 1 MiB（httpapi/client_events.go）、单条 data 96 KiB（batch.go）。
/** 单批事件的上限，给 page 与 JSON 外壳留出余量。 */
const BATCH_BYTES = 900 * 1024;
/** keepalive 请求的浏览器上限是 64 KiB（同时在途的总和）。 */
const KEEPALIVE_BYTES = 60 * 1024;
const EVENT_BYTES = 90 * 1024;
const RECENT_LIMIT = 300;

type Summary = {
  route: string;
  method: string;
  path: string;
  status: number;
  outcome: string;
  count: number;
  total_ms: number;
  min_ms: number;
  max_ms: number;
  bytes: number;
  first_at: number;
  last_at: number;
};

type RecorderState = {
  page: PageInfo;
  pending: DiagnosticEvent[];
  carried: StoredBatch[];
  dropped: number;
  summaries: Map<string, Summary>;
  authenticated: boolean;
  /** 每次退出登录加一：退出前发出、之后失败的批次不再放回队列，不会随下一个登录的人上传。 */
  session: number;
  uploading: boolean;
  timer: ReturnType<typeof setInterval> | null;
  environment: () => Record<string, unknown>;
  /** 未包装的 fetch：上传本身不进记录，避免循环。 */
  fetch: typeof fetch;
  /** 本页最近的记录（不论是否已上传），现场检查用。 */
  recent: DiagnosticEvent[];
};

let state: RecorderState | null = null;

export function startRecorder(options: { build: string; fetch: typeof fetch; environment: () => Record<string, unknown> }): void {
  const page: PageInfo = {
    page_id: newPageId(),
    started_at: new Date().toISOString(),
    frontend_build: options.build,
    user_agent: navigator.userAgent,
    origin: location.origin,
    environment: {},
  };
  state = {
    page,
    pending: [],
    carried: loadStored(),
    dropped: 0,
    summaries: new Map(),
    authenticated: false,
    session: 0,
    uploading: false,
    timer: setInterval(() => void flush(false), FLUSH_INTERVAL_MS),
    environment: options.environment,
    fetch: options.fetch,
    recent: [],
  };
  document.addEventListener("visibilitychange", onVisibility);
  window.addEventListener("pagehide", onPageHide);
}

export function stopRecorder(): void {
  if (state === null) return;
  if (state.timer !== null) clearInterval(state.timer);
  document.removeEventListener("visibilitychange", onVisibility);
  window.removeEventListener("pagehide", onPageHide);
  state = null;
}

export function currentPageId(): string | null {
  return state?.page.page_id ?? null;
}

export function recentEvents(): readonly DiagnosticEvent[] {
  return state?.recent ?? [];
}

/** 登录状态：登录后补传缓存；退出时丢掉登录期间还没传完的记录。 */
export function setRecorderAuthenticated(authenticated: boolean): void {
  if (state === null || state.authenticated === authenticated) return;
  state.authenticated = authenticated;
  if (authenticated) {
    void flush(false);
    return;
  }
  state.session += 1;
  state.pending = [];
  state.summaries.clear();
  state.dropped = 0;
}

export function record(kind: DiagnosticKind, data: Record<string, unknown>, extra: { requestId?: string | null; status?: number | null; route?: string } = {}): void {
  if (state === null) return;
  const event: DiagnosticEvent = {
    occurred_at: new Date().toISOString(),
    kind,
    route: clip(extra.route ?? location.pathname, 512),
    request_id: extra.requestId ?? null,
    status: extra.status ?? null,
    data: boundData(data),
  };
  push(event);
}

/** 成功的请求不逐条记录：同一方法、路径（编号归一）、状态码在 60 秒窗口内合并成一条。 */
export function recordSummary(entry: { method: string; url: string; status: number; outcome: string; durationMs: number; bytes: number }): void {
  if (state === null) return;
  const path = normalizePath(pathOf(entry.url));
  const key = `${entry.method} ${path} ${entry.status} ${entry.outcome}`;
  const now = Date.now();
  const summary = state.summaries.get(key);
  if (summary === undefined) {
    state.summaries.set(key, {
      route: location.pathname,
      method: entry.method,
      path,
      status: entry.status,
      outcome: entry.outcome,
      count: 1,
      total_ms: entry.durationMs,
      min_ms: entry.durationMs,
      max_ms: entry.durationMs,
      bytes: entry.bytes,
      first_at: now,
      last_at: now,
    });
    return;
  }
  summary.count += 1;
  summary.total_ms += entry.durationMs;
  summary.min_ms = Math.min(summary.min_ms, entry.durationMs);
  summary.max_ms = Math.max(summary.max_ms, entry.durationMs);
  summary.bytes += entry.bytes;
  summary.last_at = now;
}

/** UUID、纯数字与长十六进制段换成 :id，同一接口的不同对象合并成一类。 */
function normalizePath(path: string): string {
  return path
    .split("/")
    .map((segment) => (/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(segment) || /^\d+$/.test(segment) || /^[0-9a-f]{16,}$/i.test(segment) ? ":id" : segment))
    .join("/");
}

function push(event: DiagnosticEvent): void {
  if (state === null) return;
  state.recent.push(event);
  if (state.recent.length > RECENT_LIMIT) state.recent.splice(0, state.recent.length - RECENT_LIMIT);
  if (state.pending.length >= MAX_PENDING) {
    state.dropped += 1;
    return;
  }
  state.pending.push(event);
}

/** 单条 data 超过上限时，把最长的字符串字段逐个截短。 */
function boundData(data: Record<string, unknown>): Record<string, unknown> {
  if (utf8Bytes(JSON.stringify(data)) <= EVENT_BYTES) return data;
  const copy: Record<string, unknown> = { ...data, truncated: true };
  const keys = Object.keys(copy).sort((a, b) => utf8Bytes(JSON.stringify(copy[b])) - utf8Bytes(JSON.stringify(copy[a])));
  for (const key of keys) {
    const value = copy[key];
    copy[key] = typeof value === "string" ? clip(value, 8 * 1024) : clip(JSON.stringify(value), 8 * 1024);
    if (utf8Bytes(JSON.stringify(copy)) <= EVENT_BYTES) break;
  }
  return copy;
}

function drainSummaries(all: boolean): void {
  if (state === null) return;
  const now = Date.now();
  for (const [key, summary] of state.summaries) {
    if (!all && now - summary.first_at < SUMMARY_WINDOW_MS) continue;
    state.summaries.delete(key);
    push({
      occurred_at: new Date(summary.first_at).toISOString(),
      kind: "request_summary",
      route: clip(summary.route, 512),
      request_id: null,
      status: summary.status,
      data: {
        method: summary.method,
        path: summary.path,
        outcome: summary.outcome,
        count: summary.count,
        avg_ms: Math.round(summary.total_ms / summary.count),
        min_ms: summary.min_ms,
        max_ms: summary.max_ms,
        bytes: summary.bytes,
        last_at: new Date(summary.last_at).toISOString(),
      },
    });
  }
}

function takeDropped(): void {
  if (state === null || state.dropped === 0) return;
  const count = state.dropped;
  state.dropped = 0;
  state.pending.push({ occurred_at: new Date().toISOString(), kind: "dropped", route: location.pathname, request_id: null, status: null, data: { count, reason: "client_buffer_full" } });
}

function currentPage(): PageInfo {
  if (state === null) throw new Error("诊断记录未启动");
  return { ...state.page, environment: state.environment() };
}

/** 取出一批：至多 200 条且序列化后不超过上限。 */
function takeBatch(events: DiagnosticEvent[], limitBytes: number): DiagnosticEvent[] {
  const batch: DiagnosticEvent[] = [];
  let size = 0;
  while (events.length > 0 && batch.length < BATCH_EVENTS) {
    const next = events[0];
    if (next === undefined) break;
    const bytes = utf8Bytes(JSON.stringify(next));
    if (batch.length > 0 && size + bytes > limitBytes) break;
    batch.push(next);
    events.shift();
    size += bytes;
  }
  return batch;
}

async function send(page: PageInfo, events: DiagnosticEvent[], keepalive: boolean): Promise<"ok" | "unauthorized" | "failed"> {
  if (state === null) return "failed";
  try {
    const response = await state.fetch(CLIENT_EVENTS_PATH, {
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      keepalive,
      headers: { "Content-Type": "application/json", Accept: "application/json" },
      body: JSON.stringify({ page, events }),
    });
    if (response.status === 401) return "unauthorized";
    // 400 是这批记录本身不合格：丢掉，不反复重传。
    return response.ok || response.status === 400 ? "ok" : "failed";
  } catch {
    return "failed";
  }
}

async function flush(final: boolean): Promise<void> {
  if (state === null || state.uploading) return;
  drainSummaries(final);
  takeDropped();
  if (!state.authenticated) {
    if (final) persist();
    return;
  }
  state.uploading = true;
  const session = state.session;
  try {
    while (state !== null && state.carried.length > 0) {
      const stored = state.carried[0];
      if (stored === undefined) break;
      const events = takeBatch(stored.events, final ? KEEPALIVE_BYTES : BATCH_BYTES);
      if (events.length === 0) {
        state.carried.shift();
        continue;
      }
      const result = await send(stored.page, events, final);
      if (state === null || state.session !== session) return;
      if (result !== "ok") {
        stored.events.unshift(...events);
        return;
      }
      if (stored.events.length === 0) state.carried.shift();
      saveStored(state.carried);
      if (final) return;
    }
    while (state !== null && state.pending.length > 0) {
      const page = currentPage();
      const events = takeBatch(state.pending, final ? KEEPALIVE_BYTES : BATCH_BYTES);
      const result = await send(page, events, final);
      if (state === null || state.session !== session) return;
      if (result !== "ok") {
        // 没传出去的放回队首，下一轮再传；仍受总数上限约束。
        state.pending.unshift(...events);
        if (state.pending.length > MAX_PENDING) state.dropped += state.pending.splice(MAX_PENDING).length;
        return;
      }
      if (final) return;
    }
  } finally {
    if (state !== null) state.uploading = false;
  }
}

function onVisibility(): void {
  if (document.visibilityState === "hidden") void flush(true);
}

function onPageHide(): void {
  void flush(true);
  if (state !== null && !state.authenticated) persist();
}

/** 未登录时把记录留到同一标签页的下一次加载（登录页刷新、登录后跳转）。 */
function persist(): void {
  if (state === null) return;
  const batches = [...state.carried];
  if (state.pending.length > 0) batches.push({ page: currentPage(), events: state.pending.slice(-MAX_STORED) });
  saveStored(batches);
}

function saveStored(batches: StoredBatch[]): void {
  try {
    let total = 0;
    const kept: StoredBatch[] = [];
    for (const batch of [...batches].reverse()) {
      const events = batch.events.slice(-(MAX_STORED - total));
      if (events.length === 0) break;
      kept.unshift({ page: batch.page, events });
      total += events.length;
    }
    if (kept.length === 0) sessionStorage.removeItem(STORAGE_KEY);
    else sessionStorage.setItem(STORAGE_KEY, JSON.stringify(kept));
  } catch {
    // 存储不可用或已满：放弃缓存，不影响页面。
  }
}

function loadStored(): StoredBatch[] {
  try {
    const raw = sessionStorage.getItem(STORAGE_KEY);
    sessionStorage.removeItem(STORAGE_KEY);
    if (raw === null) return [];
    const parsed: unknown = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed.filter((item): item is StoredBatch => typeof item === "object" && item !== null && "page" in item && "events" in item && Array.isArray((item as StoredBatch).events));
  } catch {
    return [];
  }
}

/** 测试用：立即上传（含未满窗口的合并记录）。 */
export function flushNow(): Promise<void> {
  return flush(false).then(() => {
    drainSummaries(true);
    return flush(false);
  });
}
