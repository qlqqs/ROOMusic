import { useSyncExternalStore } from "react";

/**
 * 配色偏好：浅色、深色或跟随系统。每台设备各记各的（localStorage），默认跟随系统。
 * index.html 的内联脚本在样式生效前按同一键名与规则写好 <html data-theme>，首屏不闪；这里接管之后的切换与系统配色变化。
 * 存储不可用（隐私模式、被禁用）时按跟随系统处理，切换只在本次页面里生效。
 */
export type ColorSchemePreference = "light" | "dark" | "system";
export type ColorScheme = "light" | "dark";

export const COLOR_SCHEME_STORAGE_KEY = "roomusic:color-scheme";
const DARK_QUERY = "(prefers-color-scheme: dark)";
/** 浏览器地址栏与 PWA 状态栏的颜色：与两套 --color-bg 相同。 */
const THEME_COLORS: Record<ColorScheme, string> = { light: "#f3f2f2", dark: "#1f1d1c" };

const listeners = new Set<() => void>();
let state: { preference: ColorSchemePreference; scheme: ColorScheme } | null = null;

function readPreference(): ColorSchemePreference {
  try {
    const saved = window.localStorage.getItem(COLOR_SCHEME_STORAGE_KEY);
    return saved === "light" || saved === "dark" ? saved : "system";
  } catch {
    return "system";
  }
}

function resolve(preference: ColorSchemePreference): ColorScheme {
  if (preference !== "system") return preference;
  return window.matchMedia(DARK_QUERY).matches ? "dark" : "light";
}

function apply(scheme: ColorScheme): void {
  document.documentElement.dataset.theme = scheme;
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", THEME_COLORS[scheme]);
}

function update(preference: ColorSchemePreference): void {
  const scheme = resolve(preference);
  const changed = state === null || state.preference !== preference || state.scheme !== scheme;
  state = { preference, scheme };
  apply(scheme);
  if (changed) listeners.forEach((notify) => notify());
}

/** 启动时调用一次：读出偏好、写好 data-theme，并跟随系统配色的变化（只在偏好是跟随系统时生效）。 */
export function initColorScheme(): void {
  update(readPreference());
  window.matchMedia(DARK_QUERY).addEventListener("change", () => {
    if (state?.preference === "system") update("system");
  });
}

export function setColorSchemePreference(preference: ColorSchemePreference): void {
  try {
    if (preference === "system") window.localStorage.removeItem(COLOR_SCHEME_STORAGE_KEY);
    else window.localStorage.setItem(COLOR_SCHEME_STORAGE_KEY, preference);
  } catch {
    // 存不下就只在本次页面里生效。
  }
  update(preference);
}

function current(): { preference: ColorSchemePreference; scheme: ColorScheme } {
  if (state === null) {
    const preference = readPreference();
    state = { preference, scheme: resolve(preference) };
  }
  return state;
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** 当前的偏好与实际配色（跟随系统时随系统变化）。 */
export function useColorScheme(): { preference: ColorSchemePreference; scheme: ColorScheme } {
  const preference = useSyncExternalStore(subscribe, () => current().preference);
  const scheme = useSyncExternalStore(subscribe, () => current().scheme);
  return { preference, scheme };
}
