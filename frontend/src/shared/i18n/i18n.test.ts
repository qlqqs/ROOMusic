import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { applyLocale, currentLocale, defineMessages, LOCALE_SWITCH_ENABLED, messagesFor, perLocale, resolveLocale } from ".";

afterEach(() => applyLocale("system", "zh-CN"));

describe("resolveLocale", () => {
  it("显式选择的语言直接生效，开放前也一样", () => {
    expect(resolveLocale("en", ["zh-CN"], false)).toBe("en");
    expect(resolveLocale("zh-CN", ["en-US"], true)).toBe("zh-CN");
  });

  it("开放前跟随浏览器一律是简体中文", () => {
    expect(resolveLocale("system", ["en-US"], false)).toBe("zh-CN");
  });

  it("开放后按首选语言：任何中文都用简体中文，其他用英文", () => {
    expect(resolveLocale("system", ["zh-TW", "en"], true)).toBe("zh-CN");
    expect(resolveLocale("system", ["zh"], true)).toBe("zh-CN");
    expect(resolveLocale("system", ["en-GB", "zh-CN"], true)).toBe("en");
    expect(resolveLocale("system", ["ja"], true)).toBe("en");
    expect(resolveLocale("system", [], true)).toBe("en");
  });
});

describe("index.html 的首屏语言脚本", () => {
  it("开放开关与 locale.ts 一致", () => {
    const html = readFileSync(resolve(process.cwd(), "index.html"), "utf8");
    expect(html).toContain(`var switchEnabled = ${String(LOCALE_SWITCH_ENABLED)};`);
    expect(html).toContain('localStorage.getItem("roomusic:locale")');
  });
});

describe("词条", () => {
  const catalog = defineMessages({
    zh: { title: "曲库", albums: (n: number) => `${n} 张专辑` },
    en: { title: "Library", albums: (n) => (n === 1 ? "1 album" : `${n} albums`) },
  });

  it("按当前语言取词条，换语言后跟着换", () => {
    expect(currentLocale()).toBe("zh-CN");
    expect(messagesFor(catalog).albums(2)).toBe("2 张专辑");
    applyLocale("en", "en");
    expect(document.documentElement.lang).toBe("en");
    expect(messagesFor(catalog).title).toBe("Library");
    expect(messagesFor(catalog).albums(1)).toBe("1 album");
  });

  it("按语言缓存的对象各建一次", () => {
    const made: string[] = [];
    const get = perLocale((locale) => {
      made.push(locale);
      return { locale };
    });
    expect(get()).toBe(get());
    applyLocale("en", "en");
    expect(get().locale).toBe("en");
    expect(made).toEqual(["zh-CN", "en"]);
  });

  it("英文缺键、多键或参数不同时类型检查失败", () => {
    defineMessages({
      zh: { a: "甲", b: "乙" },
      // @ts-expect-error 缺少 b
      en: { a: "A" },
    });
    defineMessages({
      zh: { a: "甲" },
      // @ts-expect-error 多出 c
      en: { a: "A", c: "C" },
    });
    defineMessages({
      zh: { count: (n: number) => `${n} 首` },
      // @ts-expect-error 参数类型不同
      en: { count: (n: string) => n },
    });
    defineMessages({
      zh: { a: "甲" },
      // @ts-expect-error 字符串词条不能写成函数
      en: { a: () => "A" },
    });
  });
});
