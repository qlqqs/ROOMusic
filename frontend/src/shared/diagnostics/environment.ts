// 运行环境：浏览器、屏幕、语言、时区、网络、存储，以及页面加载的前端产物与后端当前产物是否一致。

import { suppressedErrorCount } from "./errors";
import { record } from "./recorder";
import { clip, isSecretKey, REDACTED, redactUrl } from "./redact";

/** 页面入口脚本的文件名（Vite 产物带内容哈希）；后端在 X-RooMusic-Frontend 头里给出当前产物的同一个名字。 */
export function currentFrontendBuild(): string {
  const script = document.querySelector<HTMLScriptElement>('script[type="module"][src]');
  const src = script?.getAttribute("src") ?? "";
  return src.split("/").pop() ?? "";
}

type Connection = { effectiveType?: string; downlink?: number; rtt?: number; saveData?: boolean };

let storageEstimate: { usage: number | undefined; quota: number | undefined } | null = null;
let backendFrontend: string | null = null;

export function setBackendFrontend(value: string): boolean {
  const changed = backendFrontend !== value;
  backendFrontend = value;
  return changed;
}

export function environmentSnapshot(frontendBuild: string): Record<string, unknown> {
  const connection = (navigator as Navigator & { connection?: Connection }).connection;
  return {
    frontend_build: frontendBuild,
    backend_frontend_build: backendFrontend,
    build_match: backendFrontend === null ? null : backendFrontend === frontendBuild,
    url: redactUrl(location.href),
    origin: location.origin,
    referrer: document.referrer ? redactUrl(document.referrer) : null,
    secure_context: window.isSecureContext,
    online: navigator.onLine,
    visibility: document.visibilityState,
    languages: [...navigator.languages],
    document_language: document.documentElement.lang,
    time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    utc_offset_minutes: -new Date().getTimezoneOffset(),
    screen: { width: screen.width, height: screen.height, color_depth: screen.colorDepth },
    viewport: { width: innerWidth, height: innerHeight, device_pixel_ratio: devicePixelRatio },
    color_scheme: matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light",
    reduced_motion: matchMedia("(prefers-reduced-motion: reduce)").matches,
    pointer: matchMedia("(pointer: coarse)").matches ? "coarse" : "fine",
    standalone: matchMedia("(display-mode: standalone)").matches,
    hardware_concurrency: navigator.hardwareConcurrency,
    device_memory: (navigator as Navigator & { deviceMemory?: number }).deviceMemory ?? null,
    cookie_enabled: navigator.cookieEnabled,
    service_worker_controlled: navigator.serviceWorker?.controller != null,
    connection: connection === undefined ? null : { effective_type: connection.effectiveType, downlink: connection.downlink, rtt: connection.rtt, save_data: connection.saveData },
    storage: storageEstimate,
    suppressed_errors: suppressedErrorCount(),
  };
}

function refreshStorageEstimate(): void {
  void navigator.storage
    ?.estimate()
    .then((estimate) => {
      storageEstimate = { usage: estimate.usage, quota: estimate.quota };
    })
    .catch(() => undefined);
}

export function watchEnvironment(frontendBuild: string): () => void {
  refreshStorageEstimate();
  const snapshot = () => record("environment", environmentSnapshot(frontendBuild));
  snapshot();
  const onOnline = () => record("environment", { change: "online", online: navigator.onLine });
  let resizeTimer: ReturnType<typeof setTimeout> | null = null;
  const onResize = () => {
    if (resizeTimer !== null) clearTimeout(resizeTimer);
    resizeTimer = setTimeout(() => record("environment", { change: "viewport", viewport: { width: innerWidth, height: innerHeight, device_pixel_ratio: devicePixelRatio } }), 3_000);
  };
  const onVisibility = () => record("action", { type: "visibility", state: document.visibilityState });
  const onLanguage = () => record("environment", { change: "language", languages: [...navigator.languages] });
  window.addEventListener("online", onOnline);
  window.addEventListener("offline", onOnline);
  window.addEventListener("resize", onResize);
  window.addEventListener("languagechange", onLanguage);
  document.addEventListener("visibilitychange", onVisibility);
  return () => {
    window.removeEventListener("online", onOnline);
    window.removeEventListener("offline", onOnline);
    window.removeEventListener("resize", onResize);
    window.removeEventListener("languagechange", onLanguage);
    document.removeEventListener("visibilitychange", onVisibility);
    if (resizeTimer !== null) clearTimeout(resizeTimer);
  };
}

/** 本地存储的键与值（凭据样式的值屏蔽），Cookie 只给名字。 */
export function storageSnapshot(): Record<string, unknown> {
  const read = (storage: Storage) => {
    const entries: Record<string, string> = {};
    for (let index = 0; index < storage.length; index += 1) {
      const key = storage.key(index);
      if (key === null) continue;
      const value = storage.getItem(key) ?? "";
      entries[key] = isSecretKey(key) ? REDACTED : clip(value, 4096);
    }
    return entries;
  };
  return {
    local_storage: read(localStorage),
    session_storage: read(sessionStorage),
    cookie_names: document.cookie
      .split(";")
      .map((part) => part.split("=")[0]?.trim() ?? "")
      .filter(Boolean),
    estimate: storageEstimate,
  };
}
