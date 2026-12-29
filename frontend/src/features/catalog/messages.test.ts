import { describe, expect, it } from "vitest";
import { boundedTotalText } from "../../shared/lib/pagination";
import { catalogMessages } from "./messages";

describe("列表总数的文字", () => {
  const texts = (total: number, total_relation: "eq" | "gte", filtered = true) => {
    const text = boundedTotalText({ total, total_relation });
    return [catalogMessages["zh-CN"], catalogMessages.en].flatMap((m) => [m.albumTotal(filtered, total, text), m.songTotal(filtered, total, text)]);
  };

  it("只是下界时带“+”，英文用复数", () => {
    expect(texts(1000, "gte")).toEqual(["找到 1,000+ 张专辑", "找到 1,000+ 首歌曲", "Found 1,000+ albums", "Found 1,000+ songs"]);
  });

  it("精确时照原数，英文按数量用单复数", () => {
    expect(texts(1, "eq")).toEqual(["找到 1 张专辑", "找到 1 首歌曲", "Found 1 album", "Found 1 song"]);
    expect(texts(1234, "eq", false)).toEqual(["共 1,234 张专辑", "共 1,234 首歌曲", "1,234 albums", "1,234 songs"]);
  });
});
