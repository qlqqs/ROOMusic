import { describe, expect, it } from "vitest";
import { parseSongSearch } from "./song-search";

describe("歌曲页地址", () => {
  it.each(["added_at_desc", "artist"])("保留排序 %s、去掉筛选词首尾空白并转换页码", (sort) => {
    expect(parseSongSearch({ q: "  First Light  ", sort, page: "03" })).toEqual({ q: "First Light", sort, page: 3 });
  });

  it.each(["title", "unknown"])("地址省略排序 %s", (sort) => {
    expect(parseSongSearch({ sort })).toEqual({ q: undefined, sort: undefined, page: undefined });
  });

  it.each([1, "1", 0, -1, 2.5, "x"])("舍弃无效或默认页码 %s", (page) => {
    expect(parseSongSearch({ page }).page).toBeUndefined();
  });

  it.each([1984, "1984"])("数字形筛选词 %j 保留为文本", (q) => {
    expect(parseSongSearch({ q }).q).toBe("1984");
  });

  it.each(["   ", "长".repeat(67), false])("舍弃无效筛选词 %j", (q) => {
    expect(parseSongSearch({ q }).q).toBeUndefined();
  });
});
