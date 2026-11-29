import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const KEY = "roomusic:color-scheme";

/** 可切换的系统配色：返回改变系统配色的函数（触发 change 监听）。 */
function installSystemScheme(dark: boolean): (next: boolean) => void {
  let matches = dark;
  const listeners = new Set<() => void>();
  window.matchMedia = (query: string) =>
    ({
      get matches() {
        return query === "(prefers-color-scheme: dark)" ? matches : false;
      },
      media: query,
      onchange: null,
      addEventListener: (_type: string, listener: () => void) => {
        listeners.add(listener);
      },
      removeEventListener: (_type: string, listener: () => void) => {
        listeners.delete(listener);
      },
      addListener: () => undefined,
      removeListener: () => undefined,
      dispatchEvent: () => false,
    }) as unknown as MediaQueryList;
  return (next) => {
    matches = next;
    listeners.forEach((notify) => notify());
  };
}

/** 每个用例用新的模块实例：偏好与系统监听是模块级状态。 */
async function load() {
  vi.resetModules();
  return import("./color-scheme");
}

const theme = () => document.documentElement.dataset.theme;
const themeColor = () => document.querySelector('meta[name="theme-color"]')?.getAttribute("content");

const originalMatchMedia = window.matchMedia;

beforeEach(() => {
  const meta = document.createElement("meta");
  meta.name = "theme-color";
  document.head.append(meta);
});

afterEach(() => {
  window.localStorage.clear();
  delete document.documentElement.dataset.theme;
  document.querySelector('meta[name="theme-color"]')?.remove();
  window.matchMedia = originalMatchMedia;
  vi.restoreAllMocks();
});

describe("配色偏好", () => {
  it("没有保存时跟随系统：启动写好 data-theme 与地址栏颜色，系统切换时跟着变", async () => {
    const setSystem = installSystemScheme(true);
    const { initColorScheme } = await load();
    initColorScheme();
    expect(theme()).toBe("dark");
    expect(themeColor()).toBe("#1f1d1c");
    setSystem(false);
    expect(theme()).toBe("light");
    expect(themeColor()).toBe("#f3f2f2");
  });

  it("选了浅色或深色后存进本机，不再跟随系统；改回跟随系统时删掉保存的值", async () => {
    const setSystem = installSystemScheme(false);
    const { initColorScheme, setColorSchemePreference } = await load();
    initColorScheme();
    setColorSchemePreference("dark");
    expect(window.localStorage.getItem(KEY)).toBe("dark");
    expect(theme()).toBe("dark");
    setSystem(true);
    setSystem(false);
    expect(theme()).toBe("dark");
    setColorSchemePreference("system");
    expect(window.localStorage.getItem(KEY)).toBeNull();
    expect(theme()).toBe("light");
  });

  it("启动时读出保存的值；不认识的值按跟随系统处理", async () => {
    installSystemScheme(true);
    window.localStorage.setItem(KEY, "light");
    let module = await load();
    module.initColorScheme();
    expect(theme()).toBe("light");
    window.localStorage.setItem(KEY, "sepia");
    module = await load();
    module.initColorScheme();
    expect(theme()).toBe("dark");
  });

  it("存储不可用时按跟随系统处理，切换仍在本次页面里生效", async () => {
    installSystemScheme(false);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("blocked");
    });
    const { initColorScheme, setColorSchemePreference } = await load();
    initColorScheme();
    expect(theme()).toBe("light");
    setColorSchemePreference("dark");
    expect(theme()).toBe("dark");
  });
});
