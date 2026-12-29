import { describe, expect, it } from "vitest";
import { boundedTotalText, pageCountOf, pageWindow, parsePageParam } from "./pagination";

describe("boundedTotalText", () => {
  it.each([
    [{ total: 999, total_relation: "eq" }, "999"],
    [{ total: 1000, total_relation: "eq" }, "1,000"],
    [{ total: 1000, total_relation: "gte" }, "1,000+"],
  ] as const)("%j 写成 %s", (total, text) => {
    expect(boundedTotalText(total)).toBe(text);
  });
});

describe("parsePageParam", () => {
  it("接受 2 及以上的整数，数字与纯数字字符串都可以", () => {
    expect(parsePageParam(2)).toBe(2);
    expect(parsePageParam(37)).toBe(37);
    expect(parsePageParam("5")).toBe(5);
    expect(parsePageParam("03")).toBe(3);
    expect(parsePageParam(1_000_000)).toBe(1_000_000);
  });

  it.each([
    ["第 1 页是默认值，不保留", 1],
    ["0", 0],
    ["负数", -2],
    ["小数", 2.5],
    ["过大", 1_000_001],
    ["Infinity", Number.POSITIVE_INFINITY],
    ["NaN", Number.NaN],
    ["非数字字符串", "abc"],
    ["带符号的字符串", "-3"],
    ["小数字符串", "2.5"],
    ["空字符串", ""],
    ["布尔值", true],
    ["对象", {}],
    ["数组", [3]],
    ["null", null],
    ["undefined", undefined],
  ])("拒绝：%s", (_name, value) => {
    expect(parsePageParam(value)).toBeUndefined();
  });
});

describe("pageCountOf", () => {
  it("向上取整；没有数据时为 0", () => {
    expect(pageCountOf(0, 20)).toBe(0);
    expect(pageCountOf(1, 20)).toBe(1);
    expect(pageCountOf(20, 20)).toBe(1);
    expect(pageCountOf(21, 20)).toBe(2);
    expect(pageCountOf(95, 20)).toBe(5);
  });

  it("页大小不合法时不除零", () => {
    expect(pageCountOf(10, 0)).toBe(0);
  });
});

describe("pageWindow", () => {
  it.each([
    { pageCount: 0, page: 1, items: [] },
    { pageCount: 1, page: 1, items: [1] },
    { pageCount: 7, page: 4, items: [1, 2, 3, 4, 5, 6, 7] },
    { pageCount: 8, page: 4, items: [1, 2, 3, 4, 5, "gap", 8] },
    { pageCount: 8, page: 5, items: [1, "gap", 4, 5, 6, 7, 8] },
    { pageCount: 20, page: 4, items: [1, 2, 3, 4, 5, "gap", 20] },
    { pageCount: 20, page: 5, items: [1, "gap", 4, 5, 6, "gap", 20] },
    { pageCount: 20, page: 16, items: [1, "gap", 15, 16, 17, "gap", 20] },
    { pageCount: 20, page: 17, items: [1, "gap", 16, 17, 18, 19, 20] },
    { pageCount: 20, page: 21, items: [1, "gap", 16, 17, 18, 19, 20] },
  ])("已知总数 $pageCount，第 $page 页", ({ pageCount, page, items }) => {
    expect(pageWindow(page, { pageCount })).toEqual(items);
  });

  it.each([
    { page: 1, hasMore: false, items: [1] },
    { page: 1, hasMore: true, items: [1, 2] },
    { page: 2, hasMore: false, items: [1, 2] },
    { page: 2, hasMore: true, items: [1, 2, 3] },
    { page: 3, hasMore: false, items: [1, 2, 3] },
    { page: 3, hasMore: true, items: [1, 2, 3, 4] },
    { page: 4, hasMore: false, items: [1, 2, 3, 4] },
    { page: 4, hasMore: true, items: [1, 2, 3, 4, 5] },
    { page: 5, hasMore: false, items: [1, "gap", 3, 4, 5] },
    { page: 5, hasMore: true, items: [1, "gap", 3, 4, 5, 6] },
  ])("未知总数，第 $page 页，hasMore 为 $hasMore", ({ page, hasMore, items }) => {
    expect(pageWindow(page, { hasMore })).toEqual(items);
  });
});
