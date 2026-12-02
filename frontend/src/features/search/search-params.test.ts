import { describe, expect, it } from "vitest";
import { draftQueryOf, parseSearchPageSearch, searchPageFor } from "./search-params";

describe("搜索地址与草稿", () => {
  it.each(["artists", "albums", "tracks"])("保留原样查询、恢复 %s 类别和页码", (type) => {
    expect(parseSearchPageSearch({ q: "  Ｂeyoncé 周杰倫  ", type, page: "02" })).toStrictEqual({
      q: "Ｂeyoncé 周杰倫", type, page: 2,
    });
  });

  it.each([undefined, null, "", "bad", "1.5", "-2", 0, 1, 1.5, Infinity, 1_000_001])("非法或默认页码 %s 归一，保留类别", (page) => {
    expect(parseSearchPageSearch({ q: "爱", type: "tracks", page })).toStrictEqual({ q: "爱", type: "tracks", page: undefined });
  });

  it.each([undefined, "all", "unknown"])("类别 %s 回到总览，忽略页码和旧分页参数", (type) => {
    expect(parseSearchPageSearch({ q: "爱", type, page: 2, artists_page: 2, albums_page: 3, tracks_page: 4 }))
      .toStrictEqual({ q: "爱", type: undefined, page: undefined });
  });

  it("换词回到总览，保留用户写法", () => {
    expect(searchPageFor("Beyoncé")).toStrictEqual({ q: "Beyoncé", type: undefined, page: undefined });
  });

  it("空白不查，单字可查；长度按 UTF-8 字节而非字符数限制", () => {
    expect(draftQueryOf(" \n　 ")).toEqual({ kind: "empty" });
    expect(draftQueryOf(" 爱 ")).toEqual({ kind: "ready", q: "爱" });
    for (const q of ["a".repeat(200), "爱".repeat(66) + "ab", "🎵".repeat(50)]) {
      expect(draftQueryOf(` ${q} `)).toEqual({ kind: "ready", q });
      expect(parseSearchPageSearch({ q }).q).toBe(q);
      expect(draftQueryOf(q + "a")).toEqual({ kind: "too_long" });
      expect(parseSearchPageSearch({ q: q + "a" }).q).toBeUndefined();
    }
  });
});
