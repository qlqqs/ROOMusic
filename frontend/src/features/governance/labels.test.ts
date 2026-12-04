import { expect, it } from "vitest";
import { reviewIssueLabel } from "./labels";

it("插件资料的问题键区分发行封面和曲目歌词", () => {
  expect(reviewIssueLabel("plugin_unverified:artwork")).toBe("封面（插件资料未核对）");
  expect(reviewIssueLabel("plugin_unverified:00000000-0000-4000-8000-000000000001:lyrics")).toBe("曲目的歌词（插件资料未核对）");
});
