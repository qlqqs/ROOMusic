import { expect, it } from "vitest";
import { diffParts } from "./text-diff";

const same = (text: string) => ({ text, changed: false });
const changed = (text: string) => ({ text, changed: true });

it("对齐公共文字，只标出替换的撇号与插入的空格", () => {
  expect(diffParts("Don't Go", "Don’t  Go")).toEqual([
    [same("Don"), changed("'"), same("t Go")],
    [same("Don"), changed("’"), same("t "), changed(" "), same("Go")],
  ]);
});

it("没有公共字符时整段标出", () => {
  expect(diffParts("ABC", "xyz")).toEqual([[changed("ABC")], [changed("xyz")]]);
});

it("任意一侧超过 400 个字符时停止逐字比较", () => {
  const long = "字".repeat(401);
  const short = "字".repeat(400);
  expect(diffParts(short, short)).toEqual([[same(short)], [same(short)]]);
  expect(diffParts(long, short)).toEqual([[changed(long)], [changed(short)]]);
  expect(diffParts(short, long)).toEqual([[changed(short)], [changed(long)]]);
});
