import { expect, it } from "vitest";
import type { StewardPageContext } from "../context/context";
import { suggestionsOf } from "./suggestions";

const general = ["最近添加了哪些专辑", "继续播放上次的内容"];
const album = ["核对此专辑的信息", "找出同一作品的其他版本", "播放此专辑"];
const playlist = [
  "帮我生成一个歌单：下雨天听的安静的歌",
  "帮我生成一个歌单：跑步用的快节奏歌曲，40 分钟左右",
  "帮我生成一个歌单：以前常听、很久没听的歌",
  "帮我生成一个歌单：和我最近常听的风格相近的歌",
];

it.each<{ page: StewardPageContext | null; expected: readonly string[] }>([
  { page: { kind: "album", path: "/albums/1" }, expected: album },
  { page: { kind: "track", path: "/albums/1" }, expected: album },
  { page: { kind: "artist", path: "/artists/1" }, expected: ["此艺人有哪些专辑", "播放此艺人的作品", "检查是否有重复的艺人"] },
  { page: { kind: "playlist", path: "/me/playlists/1" }, expected: ["播放此歌单", "此歌单中有哪些艺人", "查找并添加几首风格相近的曲目"] },
  { page: { kind: "other", path: "/inbox" }, expected: ["处理待处理页的事项", "处理待处理页外部来源没认出的专辑", "处理待处理页的重复艺人"] },
  { page: { kind: "other", path: "/me/playlists" }, expected: playlist },
  { page: { kind: "other", path: "/" }, expected: general },
  { page: null, expected: general },
])("按页面选择建议（$page）", ({ page, expected }) => {
  expect(suggestionsOf(page).map(({ text }) => text)).toEqual(expected);
});

it("生成歌单主题在整页对话提供四条歌单建议", () => {
  expect(suggestionsOf(null, "playlist").map(({ text }) => text)).toEqual(playlist);
});

it("管理员的通用建议第二条是诊断问题并提交 issue", () => {
  const admin = ["最近添加了哪些专辑", "诊断一个问题并提交 issue：", "继续播放上次的内容", "分析这次新入库歌曲的整理"];
  expect(suggestionsOf(null, null, true).map(({ text }) => text)).toEqual(admin);
  expect(suggestionsOf({ kind: "other", path: "/" }, null, true).map(({ text }) => text)).toEqual(admin);
});
