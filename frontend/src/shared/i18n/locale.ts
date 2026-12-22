import { useSyncExternalStore } from "react";

/**
 * 界面语言：简体中文或英文。偏好存在每台设备的 localStorage 里（键名 roomusic:locale），默认跟随浏览器的首选语言。
 * index.html 的内联脚本在首屏前按同一规则写好 <html lang>；切换语言写入偏好后整页重载，
 * 这样模块里缓存的格式化器和已经拼好的文字都会换掉。
 */
export const LOCALES = ["zh-CN", "en"] as const;
export type Locale = (typeof LOCALES)[number];
export type LocalePreference = Locale | "system";

export const LOCALE_STORAGE_KEY = "roomusic:locale";

/**
 * 语言切换的总开关：为 true 时显示切换入口，跟随浏览器按首选语言解析；改回 false 就回到只用简体中文（显式存下的 "en" 仍然生效）。
 * index.html 内联脚本里的 switchEnabled 必须同步修改（有测试核对）。
 */
export const LOCALE_SWITCH_ENABLED = true;

/** 首选语言是任何一种中文（zh、zh-TW、zh-Hans…）时用简体中文，其他一律用英文。 */
export function resolveLocale(preference: LocalePreference, languages: readonly string[], switchEnabled: boolean = LOCALE_SWITCH_ENABLED): Locale {
  if (preference !== "system") return preference;
  if (!switchEnabled) return "zh-CN";
  return /^zh(-|$)/i.test(languages[0] ?? "") ? "zh-CN" : "en";
}

function readPreference(): LocalePreference {
  try {
    const saved = window.localStorage.getItem(LOCALE_STORAGE_KEY);
    return saved === "zh-CN" || saved === "en" ? saved : "system";
  } catch {
    return "system";
  }
}

function browserLanguages(): readonly string[] {
  return navigator.languages.length > 0 ? navigator.languages : [navigator.language];
}

const listeners = new Set<() => void>();
let state: { preference: LocalePreference; locale: Locale } | null = null;

function current(): { preference: LocalePreference; locale: Locale } {
  if (state === null) {
    const preference = readPreference();
    state = { preference, locale: resolveLocale(preference, browserLanguages()) };
  }
  return state;
}

/** 当前的界面语言；非组件代码（报错文案、格式化）在调用时读取。 */
export function currentLocale(): Locale {
  return current().locale;
}

let accountSync: ((locale: Locale) => Promise<unknown>) | null = null;

/** 已登录时由应用装配注册：切换语言时先把解析后的语言存到账号（管家按账号语言写），失败不拦切换。 */
export function setAccountLocaleSync(sync: ((locale: Locale) => Promise<unknown>) | null): void {
  accountSync = sync;
}

/** 写入偏好后整页重载；存不下时只换本次页面的语言。已登录时先同步账号语言。 */
export async function setLocalePreference(preference: LocalePreference): Promise<void> {
  if (accountSync !== null) await accountSync(resolveLocale(preference, browserLanguages())).catch(() => undefined);
  try {
    if (preference === "system") window.localStorage.removeItem(LOCALE_STORAGE_KEY);
    else window.localStorage.setItem(LOCALE_STORAGE_KEY, preference);
  } catch {
    applyLocale(preference, resolveLocale(preference, browserLanguages()));
    return;
  }
  window.location.reload();
}

/** 不重载地换语言：用于测试，以及存储不可用时的切换。 */
export function applyLocale(preference: LocalePreference, locale: Locale): void {
  state = { preference, locale };
  document.documentElement.lang = locale;
  listeners.forEach((notify) => notify());
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useLocale(): { preference: LocalePreference; locale: Locale } {
  const preference = useSyncExternalStore(subscribe, () => current().preference);
  const locale = useSyncExternalStore(subscribe, () => current().locale);
  return { preference, locale };
}
