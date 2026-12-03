import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import { deferred } from "../../../test/deferred";
import { installFakeApi, installFakeSession, installOverviewApi } from "../../../test/fake-api";
import { jsonResponse, sampleResponse } from "../../../test/http";
import { renderApp } from "../../../test/render-app";
import type { SourceOrderDTO } from "../api/source-order";

const base = "/api/v1/admin/curation/source-order";
const lyricsPath = `${base}/lyrics`;
const lrclib = { id: "lrclib", name: "LRCLIB", locked: false };
const plugin = { id: "plugin:lyrics-demo", name: "示例歌词源", locked: false };
const lyrics = { capability: "lyrics", version: 7, sources: [lrclib, plugin] } satisfies SourceOrderDTO;
const reordered = { ...lyrics, version: 8, sources: [plugin, lrclib] };
const otherOrders: SourceOrderDTO[] = [
  {
    capability: "identification",
    version: 2,
    sources: [
      { id: "musicbrainz", name: "MusicBrainz", locked: true },
      { id: "plugin:tracks-a", name: "曲目甲", locked: false },
      { id: "plugin:tracks-b", name: "曲目乙", locked: false },
    ],
  },
  { capability: "cover_art", version: 0, sources: [{ id: "coverartarchive", name: "Cover Art Archive", locked: false }] },
  { capability: "artist_image", version: 0, sources: [] },
];

function setup() {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installOverviewApi(api);
  api.on("GET", base, () => jsonResponse(200, { items: [...otherOrders, lyrics] }));
  api.on("GET", "/api/v1/admin/plugins", () => jsonResponse(200, { items: [] }));
  renderApp({ path: "/settings/library?tab=sources" });
  return { api, user: userEvent.setup() };
}

const lyricsList = () => screen.findByRole("list", { name: "歌词的来源先后" });

function firstRow(list: HTMLElement) {
  const [row] = within(list).getAllByRole("listitem");
  if (row === undefined) throw new Error("来源先后列表缺少首行");
  return within(row);
}

it("只列出可调整的能力，锁定 MusicBrainz 并禁用到达边界的移动", async () => {
  setup();
  const section = within(await screen.findByRole("region", { name: "来源先后" }));
  const identification = await section.findByRole("list", { name: "识别的来源先后" });
  const list = within(identification);
  expect(section.getAllByRole("list")).toHaveLength(2);
  expect(section.queryByRole("list", { name: "封面的来源先后" })).toBeNull();
  expect(section.queryByRole("list", { name: "艺人图片的来源先后" })).toBeNull();
  expect(list.getAllByRole("listitem")).toHaveLength(3);
  const locked = firstRow(identification);
  expect(locked.getByText("MusicBrainz")).toBeTruthy();
  expect(locked.getByText("固定在第一位")).toBeTruthy();
  expect(locked.queryByRole("button")).toBeNull();
  expect(list.getByRole("button", { name: "上移 曲目甲（插件）" })).toHaveProperty("disabled", true);
  expect(list.getByRole("button", { name: "下移 曲目甲（插件）" })).toHaveProperty("disabled", false);
  expect(list.getByRole("button", { name: "上移 曲目乙（插件）" })).toHaveProperty("disabled", false);
  expect(list.getByRole("button", { name: "下移 曲目乙（插件）" })).toHaveProperty("disabled", true);
});

it("下移时立即更新列表并携带当前版本提交完整先后", async () => {
  const { api, user } = setup();
  const response = deferred<Response>();
  api.on("PUT", lyricsPath, () => response.promise);
  const list = await lyricsList();

  await user.click(within(list).getByRole("button", { name: "下移 LRCLIB" }));
  await waitFor(() => expect(api.requestsTo("PUT", lyricsPath).map(({ body }) => body)).toEqual([{ version: 7, sources: [plugin.id, lrclib.id] }]));
  expect(firstRow(list).getByText("示例歌词源（插件）")).toBeTruthy();
  response.resolve(jsonResponse(200, reordered));
  await waitFor(() => expect(within(list).getByRole("button", { name: "下移 LRCLIB" })).toHaveProperty("disabled", true));
});

it("版本冲突时弹出提示并重读服务器顺序，下一次移动使用新版本", async () => {
  const { api, user } = setup();
  const list = await lyricsList();
  api.on("GET", base, () => jsonResponse(200, { items: [...otherOrders, { ...lyrics, version: 12 }] }));
  api.on("PUT", lyricsPath, () => sampleResponse("curation/source-order/conflict"));

  await user.click(within(list).getByRole("button", { name: "下移 LRCLIB" }));
  expect(await screen.findByText("来源先后刚被改过，已换成最新的先后，请再调整一次。")).toBeTruthy();
  await waitFor(() => {
    expect(api.requestsTo("GET", base)).toHaveLength(2);
    expect(firstRow(list).getByText("LRCLIB")).toBeTruthy();
  });
  api.on("PUT", lyricsPath, () => jsonResponse(200, { ...reordered, version: 13 }));
  await user.click(within(list).getByRole("button", { name: "下移 LRCLIB" }));
  await waitFor(() => expect(api.requestsTo("PUT", lyricsPath).map(({ body }) => body)).toEqual([
    { version: 7, sources: [plugin.id, lrclib.id] },
    { version: 12, sources: [plugin.id, lrclib.id] },
  ]));
});
