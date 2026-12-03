import { expect, it } from "vitest";
import type { StewardPageContext } from "../context/context";
import { suggestionsOf } from "./suggestions";

const general = ["最近添加了哪些专辑", "哪些专辑信息还不全", "继续播放上次的内容"];
const album = ["核对此专辑的信息", "找出同一作品的其他版本", "播放此专辑"];
const conflicts = "处理外部匹配页有冲突的专辑";
const unmatched = "处理外部匹配页未匹配的专辑";

it.each<{
  page: StewardPageContext | null;
  search: Record<string, unknown>;
  expected: readonly string[];
}>([
  { page: { kind: "album", path: "/albums/1" }, search: {}, expected: album },
  { page: { kind: "track", path: "/albums/1" }, search: { track: "2" }, expected: album },
  { page: { kind: "artist", path: "/artists/1" }, search: {}, expected: ["此艺人有哪些专辑", "播放此艺人的作品", "检查是否有重复的艺人"] },
  { page: { kind: "playlist", path: "/me/playlists/1" }, search: {}, expected: ["播放此歌单", "此歌单中有哪些艺人", "查找并添加几首风格相近的曲目"] },
  { page: { kind: "other", path: "/issues" }, search: {}, expected: ["处理元数据页待处理的问题"] },
  { page: { kind: "other", path: "/claims" }, search: {}, expected: ["处理待认领页的发行"] },
  { page: { kind: "other", path: "/matches" }, search: {}, expected: [conflicts, unmatched] },
  { page: { kind: "other", path: "/matches" }, search: { tab: "unmatched" }, expected: [unmatched, conflicts] },
  { page: { kind: "other", path: "/artist-candidates" }, search: {}, expected: ["处理重复艺人页待处理的候选"] },
  { page: { kind: "other", path: "/" }, search: {}, expected: general },
  { page: null, search: {}, expected: general },
])("按页面和标签选择建议（$page，$search）", ({ page, search, expected }) => {
  expect(suggestionsOf(page, search).map(({ text }) => text)).toEqual(expected);
});
