import { expect, it } from "vitest";
import { diffText } from "./diff-text";

it.each([
  ["Furtw", "a", "ä", "ngler"],
  ["195", "5", "1", ""],
  ["交响曲", "九", "五", "🎵"],
  ["合奏", "🎵", "🎶", "现场"],
])("逐码点标出 %s%s 的改动", (prefix, before, after, suffix) => {
  const result = diffText(prefix + before + suffix, prefix + after + suffix);
  const common = [{ text: prefix, changed: false }];
  const tail = suffix === "" ? [] : [{ text: suffix, changed: false }];
  expect(result).toEqual({
    before: [...common, { text: before, changed: true }, ...tail],
    after: [...common, { text: after, changed: true }, ...tail],
  });
});

it.each([
  ["旧标题", "新名称"],
  ["（空）", "专辑"],
  ["专辑", "（空）"],
  ["🎵".repeat(201), "🎵".repeat(200)],
  ["🎵".repeat(200), "🎵".repeat(201)],
])("整体替换、空值占位或任一边超过 200 码点时不标片段", (before, after) => {
  expect(diffText(before, after)).toBeNull();
});

it("200 个表情码点仍可比对", () => {
  const common = "🎵".repeat(199);
  expect(diffText(common + "🎵", common + "🎶")?.after).toEqual([
    { text: common, changed: false },
    { text: "🎶", changed: true },
  ]);
});
