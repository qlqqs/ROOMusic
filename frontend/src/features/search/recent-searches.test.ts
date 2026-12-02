import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { readRecentSearches, useRecentSearches, withRecentSearch } from "./recent-searches";

const key = "roomusic:recent-searches:listener";

beforeEach(() => localStorage.clear());
afterEach(() => vi.restoreAllMocks());

describe("最近搜索", () => {
  it("新词置顶，按大小写去重，最多保留六条", () => {
    const list = ["莫扎特", "bach", "贝多芬", "德彪西", "肖邦", "舒伯特"];
    expect(withRecentSearch(list, "BACH")).toEqual(["BACH", "莫扎特", "贝多芬", "德彪西", "肖邦", "舒伯特"]);
    expect(withRecentSearch(list, "拉威尔")).toEqual(["拉威尔", "莫扎特", "bach", "贝多芬", "德彪西", "肖邦"]);
  });

  it.each(["{", '{"q":"巴赫"}', "null", "[1,null,false]"])("无法读成搜索词列表的 %s 当作空", (raw) => {
    localStorage.setItem(key, raw);
    expect(readRecentSearches("listener")).toEqual([]);
  });

  it("存储无法读取或写入时，记录搜索动作仍可完成", () => {
    const get = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new DOMException("拒绝访问", "SecurityError"); });
    const set = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("容量已满", "QuotaExceededError"); });
    const { result } = renderHook(() => useRecentSearches("listener"));
    act(() => result.current.remember("巴赫"));
    expect(get).toHaveBeenCalledWith(key);
    expect(set).toHaveBeenCalledWith(key, '["巴赫"]');
    expect(result.current.list).toEqual([]);
  });

  it("切换账号时读取独立列表，清空当前账号不会影响另一账号", () => {
    const { result, rerender } = renderHook(({ id }) => useRecentSearches(id), { initialProps: { id: "listener" } });
    act(() => result.current.remember(" 巴赫 "));
    expect(result.current.list).toEqual(["巴赫"]);
    expect(localStorage.getItem(key)).toBe('["巴赫"]');
    rerender({ id: "curator" });
    expect(result.current.list).toEqual([]);
    act(() => result.current.remember("莫扎特"));
    expect(result.current.list).toEqual(["莫扎特"]);
    expect(localStorage.getItem("roomusic:recent-searches:curator")).toBe('["莫扎特"]');
    act(() => result.current.clear());
    expect(result.current.list).toEqual([]);
    rerender({ id: "listener" });
    expect(result.current.list).toEqual(["巴赫"]);
  });
});
