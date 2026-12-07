// 资源加载失败（图片、脚本、样式）与音频元素：错误、卡顿与状态。现场检查的 player 项读 liveMediaElements。

import { accessibleName } from "./dom-text";
import { record } from "./recorder";
import { redactUrl } from "./redact";

const mediaElements = new Set<WeakRef<HTMLMediaElement>>();
const trackedMedia = new WeakSet<HTMLMediaElement>();
const mediaThrottle = new WeakMap<HTMLMediaElement, Map<string, number>>();

/** 当前还活着的媒体元素（含不在文档里的 new Audio()）。 */
export function liveMediaElements(): HTMLMediaElement[] {
  const result: HTMLMediaElement[] = [];
  for (const ref of mediaElements) {
    const element = ref.deref();
    if (element === undefined) mediaElements.delete(ref);
    else result.push(element);
  }
  return result;
}

function elementUrl(element: Element): string {
  if (element instanceof HTMLImageElement) return element.currentSrc || element.src;
  if (element instanceof HTMLScriptElement) return element.src;
  if (element instanceof HTMLLinkElement) return element.href;
  if (element instanceof HTMLMediaElement) return element.currentSrc || element.src;
  if (element instanceof HTMLSourceElement) return element.src;
  if (element instanceof HTMLIFrameElement) return element.src;
  return "";
}

export function onElementError(element: Element): void {
  if (element instanceof HTMLMediaElement) {
    // 已经跟踪的媒体元素由它自己的监听记录；文档里没播放过的元素在这里补上。
    if (trackedMedia.has(element)) return;
    trackMedia(element);
    record("media", { event: "error", ...mediaState(element) });
    return;
  }
  record("resource", { tag: element.tagName.toLowerCase(), url: redactUrl(elementUrl(element)), rel: element.getAttribute("rel"), name: accessibleName(element) });
}

export function mediaState(element: HTMLMediaElement): Record<string, unknown> {
  const buffered: Array<[number, number]> = [];
  for (let index = 0; index < element.buffered.length; index += 1) buffered.push([round(element.buffered.start(index)), round(element.buffered.end(index))]);
  return {
    tag: element.tagName.toLowerCase(),
    src: redactUrl(element.currentSrc || element.src),
    in_document: element.isConnected,
    paused: element.paused,
    ended: element.ended,
    current_time: round(element.currentTime),
    duration: Number.isFinite(element.duration) ? round(element.duration) : String(element.duration),
    ready_state: element.readyState,
    network_state: element.networkState,
    buffered,
    volume: element.volume,
    muted: element.muted,
    playback_rate: element.playbackRate,
    error: element.error === null ? null : { code: element.error.code, message: element.error.message },
  };
}

function round(value: number): number {
  return Math.round(value * 1000) / 1000;
}

const MEDIA_EVENTS = ["error", "stalled", "waiting", "abort", "emptied", "suspend"] as const;
/** 同一元素同一类事件 10 秒内只记一次（缓冲时 waiting 会连续出现）。 */
const MEDIA_THROTTLE_MS = 10_000;

function onMediaEvent(event: Event): void {
  const element = event.currentTarget;
  if (!(element instanceof HTMLMediaElement)) return;
  if (event.type === "suspend" && element.readyState >= 3) return;
  const times = mediaThrottle.get(element) ?? new Map<string, number>();
  mediaThrottle.set(element, times);
  const now = Date.now();
  if (event.type !== "error" && now - (times.get(event.type) ?? 0) < MEDIA_THROTTLE_MS) return;
  times.set(event.type, now);
  record("media", { event: event.type, ...mediaState(element) });
}

function trackMedia(element: HTMLMediaElement): void {
  if (trackedMedia.has(element)) return;
  trackedMedia.add(element);
  mediaElements.add(new WeakRef(element));
  for (const type of MEDIA_EVENTS) element.addEventListener(type, onMediaEvent);
}

export function instrumentMedia(): () => void {
  const proto = HTMLMediaElement.prototype;
  const originalPlay = proto.play;
  const originalLoad = proto.load;
  proto.play = function play(this: HTMLMediaElement) {
    trackMedia(this);
    return originalPlay.call(this);
  };
  proto.load = function load(this: HTMLMediaElement) {
    trackMedia(this);
    originalLoad.call(this);
  };
  document.querySelectorAll("audio,video").forEach((element) => trackMedia(element as HTMLMediaElement));
  return () => {
    proto.play = originalPlay;
    proto.load = originalLoad;
  };
}

/** 脚本、样式、字体等经 Performance 报告的失败或特别慢的加载（图片与脚本的失败另有 error 事件）。 */
export function observeResources(): () => void {
  if (typeof PerformanceObserver === "undefined") return () => undefined;
  const observer = new PerformanceObserver((list) => {
    for (const entry of list.getEntries() as PerformanceResourceTiming[]) {
      if (entry.initiatorType === "fetch" || entry.initiatorType === "xmlhttprequest" || entry.initiatorType === "beacon") continue;
      const status = (entry as PerformanceResourceTiming & { responseStatus?: number }).responseStatus;
      const failed = status !== undefined && status >= 400;
      if (!failed && entry.duration < 15_000) continue;
      record("resource", { source: "performance", initiator: entry.initiatorType, url: redactUrl(entry.name), status: status ?? null, duration_ms: Math.round(entry.duration), transfer_size: entry.transferSize, slow: !failed });
    }
  });
  try {
    observer.observe({ type: "resource", buffered: true });
  } catch {
    return () => undefined;
  }
  return () => observer.disconnect();
}
