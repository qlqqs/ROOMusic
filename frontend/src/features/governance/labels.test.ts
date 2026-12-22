import { expect, it } from "vitest";
import { reviewIssueLabel, suppressionSubjectName } from "./labels";

it("插件资料的问题键区分发行封面和曲目歌词", () => {
  expect(reviewIssueLabel("plugin_unverified:artwork")).toBe("封面（插件资料未核对）");
  expect(reviewIssueLabel("plugin_unverified:00000000-0000-4000-8000-000000000001:lyrics")).toBe("曲目的歌词（插件资料未核对）");
});

it.each([
  ["label", "release", "厂牌"],
  ["album_types", "release", "类型"],
  ["title", "track", "曲目标题"],
  ["external_link", "release_group_match", "外部匹配"],
  ["artist_image", "artist", "艺人图片"],
  ["local_model_grouping", "library_root", "模型归组"],
  ["correction_alias", "release", "模型修正的别名"],
  ["correction_composer", "track", "模型修正的作曲"],
  ["credit_parts_composer", "track", "作曲的署名拆分"],
  ["credit_parts_artist", "track", "曲目艺人的署名拆分"],
])("“已忽略”的类别 %s（%s）写成“%s”", (subject, target, text) => {
  expect(suppressionSubjectName(subject, target)).toBe(text);
});
