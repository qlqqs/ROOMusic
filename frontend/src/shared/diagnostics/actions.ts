// 操作轨迹：点击（按读屏名）、路由跳转、对话框，以及页面上出现的报错与提示（role=alert/status 与 aria-live 区域）。

import { accessibleName, visibleText } from "./dom-text";
import { record } from "./recorder";
import { clip, redactUrl } from "./redact";

const INTERACTIVE = 'button,a[href],[role="button"],[role="menuitem"],[role="menuitemradio"],[role="menuitemcheckbox"],[role="tab"],[role="option"],[role="switch"],[role="checkbox"],[role="radio"],[role="link"],input,select,summary,label';

function onClick(event: MouseEvent): void {
  const target = event.target instanceof Element ? event.target.closest(INTERACTIVE) : null;
  if (target === null) return;
  const role = target.getAttribute("role") ?? target.tagName.toLowerCase();
  const data: Record<string, unknown> = { type: "click", role, name: accessibleName(target) };
  if (target instanceof HTMLAnchorElement) data.href = redactUrl(target.href);
  if (target instanceof HTMLInputElement) data.input_type = target.type;
  const checked = target.getAttribute("aria-checked") ?? target.getAttribute("aria-pressed") ?? target.getAttribute("aria-selected");
  if (checked !== null) data.state = checked;
  if (target.hasAttribute("disabled") || target.getAttribute("aria-disabled") === "true") data.disabled = true;
  record("action", data);
}

let lastPath = "";

function onNavigate(kind: string): void {
  const path = `${location.pathname}${location.search}`;
  if (path === lastPath) return;
  record("action", { type: "navigate", via: kind, from: redactUrl(lastPath || "/"), to: redactUrl(path) });
  lastPath = path;
}

function instrumentHistory(): () => void {
  lastPath = `${location.pathname}${location.search}`;
  const originalPush = history.pushState;
  const originalReplace = history.replaceState;
  history.pushState = function pushState(this: History, ...args: Parameters<History["pushState"]>) {
    originalPush.apply(this, args);
    onNavigate("push");
  };
  history.replaceState = function replaceState(this: History, ...args: Parameters<History["replaceState"]>) {
    originalReplace.apply(this, args);
    onNavigate("replace");
  };
  const onPop = () => onNavigate("pop");
  window.addEventListener("popstate", onPop);
  return () => {
    history.pushState = originalPush;
    history.replaceState = originalReplace;
    window.removeEventListener("popstate", onPop);
  };
}

const LIVE_SELECTOR = '[role="alert"],[role="status"],[role="alertdialog"],[aria-live="assertive"],[aria-live="polite"]';
const recentNotices = new Map<string, number>();

function recordNotice(element: Element): void {
  const region = element.closest(LIVE_SELECTOR) ?? element;
  const text = clip(visibleText(element), 1000);
  if (text === "") return;
  const key = `${region.getAttribute("role") ?? region.getAttribute("aria-live")}\n${text}`;
  const now = Date.now();
  if (now - (recentNotices.get(key) ?? 0) < 2_000) return;
  recentNotices.set(key, now);
  if (recentNotices.size > 200) recentNotices.clear();
  const requestId = element.querySelector<HTMLElement>("[data-request-id]")?.dataset.requestId ?? region.querySelector<HTMLElement>("[data-request-id]")?.dataset.requestId ?? null;
  record("notice", { role: region.getAttribute("role") ?? `live-${region.getAttribute("aria-live")}`, text }, { requestId });
}

function onMutations(mutations: MutationRecord[]): void {
  for (const mutation of mutations) {
    for (const node of mutation.addedNodes) {
      if (!(node instanceof Element)) continue;
      if (node.matches('[role="dialog"],[role="alertdialog"],dialog')) record("action", { type: "dialog_open", name: accessibleName(node.querySelector("h1,h2,h3,[id]") ?? node) || node.getAttribute("aria-label") || "" });
      if (node.matches(LIVE_SELECTOR) || node.closest(LIVE_SELECTOR) !== null) {
        recordNotice(node);
        continue;
      }
      node.querySelectorAll(LIVE_SELECTOR).forEach(recordNotice);
    }
  }
}

export function installActions(): () => void {
  document.addEventListener("click", onClick, true);
  const observer = new MutationObserver(onMutations);
  observer.observe(document.body, { childList: true, subtree: true });
  const stopHistory = instrumentHistory();
  return () => {
    document.removeEventListener("click", onClick, true);
    observer.disconnect();
    stopHistory();
  };
}
