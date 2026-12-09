import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { TrackSummaryDTO } from "../features/catalog/api/track-summary";
import styles from "../features/personal/components/daily-mix-panel.module.css";
import { personalKeys } from "../features/personal/query-keys";
import { dailyMixDate, dailyMixOf, dailyMixPlaylistId, dailyMixTracks } from "../test/daily-mix-data";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { FakeAudio } from "../test/fake-audio";
import { installPersonalApi } from "../test/fake-personal";
import { fakeZoneServer, type FakeZoneServer } from "../test/fake-zones";
import { jsonResponse } from "../test/http";
import { PERSONAL_LISTENER_ID, respondToPersonal, seedPersonalTracks, seedPlaylist } from "../test/personal-data";
import { renderApp } from "../test/render-app";

const zones = vi.hoisted(() => ({ server: null as FakeZoneServer | null }));
vi.mock("../features/player/zones/api", async (original) => {
  const { delegatingZoneApi } = await import("../test/fake-zones");
  return {
    ...(await original<typeof import("../features/player/zones/api")>()),
    browserZoneApi: delegatingZoneApi(() => {
      if (zones.server === null) throw new Error("缺少播放区替身");
      return zones.server;
    }),
  };
});

beforeEach(() => {
  zones.server = fakeZoneServer();
  vi.stubGlobal("Audio", class { constructor() { return new FakeAudio(); } });
});

const mixPath = "/api/v1/me/daily-mix";
const playlistsPath = "/api/v1/me/playlists";
const detailPath = `${playlistsPath}/${dailyMixPlaylistId}`;
const queuePath = `${detailPath}/queue`;
const detailPage = `/me/playlists/${dailyMixPlaylistId}`;
const freshLabel = "你还没怎么听过";
const readOnlyLabel = "这个歌单由系统维护，不能编辑";

function setup() {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: "listener" });
  installOverviewApi(api);
  const data = installPersonalApi(api, { session });
  const tracks = dailyMixTracks(1, 12);
  const trackIds = tracks.map((track) => track.track_id);
  const mix = dailyMixOf(tracks);
  const ordinary = seedPlaylist(data, PERSONAL_LISTENER_ID, { name: "周末歌单" });
  function seedMixPlaylist(items: readonly TrackSummaryDTO[], revision = 1) {
    seedPersonalTracks(data, items);
    return seedPlaylist(data, PERSONAL_LISTENER_ID, {
      id: dailyMixPlaylistId,
      name: "每日推荐",
      trackIds: items.map((track) => track.track_id),
      systemKind: "daily_mix",
      revision,
    });
  }
  seedMixPlaylist(tracks);
  api.on("GET", mixPath, () => jsonResponse(200, { daily_mix: mix }));
  return { api, data, mix, ordinary, seedMixPlaylist, trackIds };
}

const mixPanel = async () => within(await screen.findByRole("region", { name: /^每日推荐/ }));
const trackTitle = (number: number) => `推荐曲目 ${number}`;

describe("换一批时没有足够的新歌", () => {
  it.each([
    { page: "概览", path: "/", count: 8 },
    { page: "每日推荐歌单详情", path: detailPage, count: 12 },
  ])("$page 保留原推荐、提示保留这一批且不广播", async ({ path, count }) => {
    const channelOpened = vi.fn();
    const postMessage = vi.fn();
    vi.stubGlobal("BroadcastChannel", class {
      constructor(name: string) { channelOpened(name); }
      postMessage = postMessage;
      close() {}
    });
    const { api, mix } = setup();
    const refreshPath = `${mixPath}/refresh`;
    api.on("POST", refreshPath, () => jsonResponse(200, { daily_mix: null }));
    const { runtime } = renderApp({ path });
    const refresh = await screen.findByRole<HTMLButtonElement>("button", { name: "换一批" });
    await screen.findByText(trackTitle(count));
    const key = personalKeys.dailyMix(runtime.session.currentGeneration());
    await waitFor(() => expect(runtime.queryClient.getQueryData(key)).toMatchObject({ data: { daily_mix: mix } }));
    expect(channelOpened).toHaveBeenCalledWith("roomusic:personal");
    postMessage.mockClear();

    await userEvent.click(refresh);

    const toast = await screen.findByText("今天没有足够的新歌可以换了，保留这一批。");
    expect(toast.closest('[role="status"]')?.getAttribute("data-tone")).toBe("info");
    expect(api.requestsTo("POST", refreshPath)).toHaveLength(1);
    expect(runtime.queryClient.getQueryData(key)).toMatchObject({ data: { daily_mix: mix } });
    const rows = path === "/"
      ? (await mixPanel()).getAllByRole("listitem")
      : within(screen.getByRole("table", { name: "歌单曲目" })).getAllByRole("row").slice(1);
    expect(rows.map((row) => within(row).getByText(/^推荐曲目 \d+$/).textContent)).toEqual(
      Array.from({ length: count }, (_, index) => trackTitle(index + 1)),
    );
    expect(refresh.disabled).toBe(false);
    expect(postMessage).not.toHaveBeenCalled();
  });
});

describe("概览的每日推荐", () => {
  it("显示更新日期、前八首、少听标记、完整歌单链接和剩余曲数", async () => {
    setup();
    renderApp();
    const panel = await mixPanel();
    expect(panel.getByText("12月9日更新")).toBeTruthy();
    const rows = panel.getAllByRole("listitem");
    expect(rows).toHaveLength(8);
    for (const [index, row] of rows.entries()) {
      const item = within(row);
      expect(item.getByText(trackTitle(index + 1))).toBeTruthy();
      const marker = item.queryByText(freshLabel);
      if (index % 2 === 0) {
        expect(marker).toBeTruthy();
        expect(marker?.closest('[aria-hidden="true"]')).toBeNull();
      } else {
        expect(marker).toBeNull();
      }
    }
    expect(panel.getByText("另外 4 首在歌单里")).toBeTruthy();
    const [link, ...otherLinks] = panel.getAllByRole("link", { name: "全部 12 首" });
    if (link === undefined) throw new Error("缺少完整歌单链接");
    expect([link, ...otherLinks].every((item) => item.getAttribute("href") === detailPage)).toBe(true);
    await userEvent.click(link);
    await screen.findByRole("heading", { level: 1, name: "每日推荐" });
  });

  it("daily_mix 为 null 时不显示区块，也不读取歌单封面", async () => {
    const { api } = setup();
    api.on("GET", mixPath, () => jsonResponse(200, { daily_mix: null }));
    const { runtime } = renderApp();
    await screen.findByRole("heading", { name: "概览" });
    const key = personalKeys.dailyMix(runtime.session.currentGeneration());
    await waitFor(() => expect(runtime.queryClient.getQueryData(key)).toMatchObject({ data: { daily_mix: null } }));
    expect(screen.queryByRole("region", { name: /^每日推荐/ })).toBeNull();
    expect(api.requestsTo("GET", detailPath)).toHaveLength(0);
  });

  it.each([
    { label: "封面播放键", index: 0 },
    { label: "单曲播放键", index: 4 },
  ])("$label 读取完整歌单、替换现有队列并从选中的曲目起播", async ({ index }) => {
    const { api, trackIds } = setup();
    const server = zones.server;
    if (server === null) throw new Error("缺少播放区替身");
    const oldTrackId = "00000000-0000-4000-8000-000000000016";
    await server.api.sendZoneCommand(server.zone().zoneId, { command: "enqueue", track_ids: [oldTrackId] });
    renderApp();
    const panel = await mixPanel();
    const play = index === 0
      ? panel.getAllByRole<HTMLButtonElement>("button", { name: "播放每日推荐" }).find((button) => button.closest(`.${styles.coverPlay}`) !== null)
      : panel.getByRole<HTMLButtonElement>("button", { name: `从《${trackTitle(index + 1)}》开始播放每日推荐` });
    if (play === undefined) throw new Error("缺少每日推荐封面播放键");
    await waitFor(() => expect(play.disabled).toBe(false));
    expect(server.queueIds()).toEqual([oldTrackId]);
    expect(api.requestsTo("GET", queuePath)).toHaveLength(0);

    await userEvent.click(play);
    await waitFor(() => expect(server.queueIds()).toEqual(trackIds));
    expect(api.requestsTo("GET", queuePath)).toHaveLength(1);
    expect(server.zone().current?.track.trackId).toBe(trackIds[index]);
  });

  it("换一批时不能重复提交且旧列表变淡，成功后换数据并重新读取歌单", async () => {
    const { api, seedMixPlaylist } = setup();
    const pending = deferred<Response>();
    api.on("POST", `${mixPath}/refresh`, () => pending.promise);
    renderApp();
    const panel = await mixPanel();
    await waitFor(() => {
      expect(api.requestsTo("GET", detailPath)).toHaveLength(1);
      expect(api.requestsTo("GET", playlistsPath)).toHaveLength(1);
    });
    const refresh = panel.getByRole<HTMLButtonElement>("button", { name: "换一批" });
    const list = panel.getByRole("list");

    await userEvent.click(refresh);
    await waitFor(() => expect(refresh.disabled).toBe(true));
    expect(list.getAttribute("aria-busy")).toBe("true");
    expect(list.hasAttribute("data-dim")).toBe(true);
    expect(panel.getByText(trackTitle(1))).toBeTruthy();
    await userEvent.click(refresh);
    expect(api.requestsTo("POST", `${mixPath}/refresh`)).toHaveLength(1);
    expect(api.requestsTo("GET", detailPath)).toHaveLength(1);

    const next = dailyMixTracks(21, 11);
    seedMixPlaylist(next, 2);
    await act(async () => { pending.resolve(jsonResponse(200, { daily_mix: dailyMixOf(next, 1) })); });
    expect(await panel.findByText(trackTitle(21))).toBeTruthy();
    expect(panel.queryByText(trackTitle(1))).toBeNull();
    expect(panel.getByText("另外 3 首在歌单里")).toBeTruthy();
    expect(list.hasAttribute("data-dim")).toBe(false);
    expect(refresh.disabled).toBe(false);
    await waitFor(() => {
      expect(api.requestsTo("GET", detailPath)).toHaveLength(2);
      expect(api.requestsTo("GET", playlistsPath)).toHaveLength(2);
    });
  });

  it("换一批失败时弹出错误提示、保留当前推荐并恢复按钮", async () => {
    const { api } = setup();
    api.on("POST", `${mixPath}/refresh`, () => jsonResponse(500, { error: { code: "internal_error", message: "换一批请求失败" }, request_id: "mix-refresh-failed" }));
    renderApp();
    const panel = await mixPanel();
    const refresh = panel.getByRole<HTMLButtonElement>("button", { name: "换一批" });
    await userEvent.click(refresh);
    expect(within(await screen.findByRole("alert")).getByText("换一批失败")).toBeTruthy();
    expect(panel.getByText(trackTitle(1))).toBeTruthy();
    expect(panel.getByRole("list").hasAttribute("data-dim")).toBe(false);
    expect(refresh.disabled).toBe(false);
  });
});

describe("每日推荐歌单", () => {
  it("详情标明只读和更新频率，只给少听曲目标点，保留行级添加操作", async () => {
    setup();
    renderApp({ path: detailPage });
    await screen.findByRole("heading", { level: 1, name: "每日推荐" });
    const lockLabel = screen.getByText(readOnlyLabel);
    expect(lockLabel.parentElement?.querySelector("svg.lucide-lock")).toBeTruthy();
    expect(screen.getByText("每天 0 点更新")).toBeTruthy();
    expect(screen.getByRole("button", { name: "换一批" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "改名" })).toBeNull();
    expect(screen.queryByRole("button", { name: /^拖动《/ })).toBeNull();

    const table = within(screen.getByRole("table", { name: "歌单曲目" }));
    await table.findAllByText(freshLabel);
    const rows = table.getAllByRole("row").slice(1);
    expect(rows).toHaveLength(12);
    for (const [index, row] of rows.entries()) {
      expect(within(row).getByText(trackTitle(index + 1))).toBeTruthy();
      expect(within(row).queryAllByText(freshLabel)).toHaveLength(index % 2 === 0 ? 1 : 0);
    }

    await userEvent.click(screen.getByRole("button", { name: "歌单操作" }));
    expect(screen.getByRole("menuitem", { name: "另存为歌单…" })).toBeTruthy();
    expect(screen.queryByRole("menuitem", { name: "删除歌单" })).toBeNull();
    await userEvent.keyboard("{Escape}");
    await userEvent.click(within(table.getByRole("row", { name: /推荐曲目 2/ })).getByRole("button", { name: "更多操作" }));
    const menu = within(screen.getByRole("menu"));
    expect(menu.getByRole("menuitem", { name: "添加到歌单…" })).toBeTruthy();
    for (const name of ["上移", "下移", "移到最前", "移到最后", "从歌单移除"]) {
      expect(menu.queryByRole("menuitem", { name })).toBeNull();
    }
  });

  it("另存为歌单等待队列读取，预填推荐日期并按队列顺序提交全部曲目", async () => {
    const { api, data, trackIds } = setup();
    const pending = deferred<Response>();
    api.on("GET", queuePath, () => pending.promise);
    renderApp({ path: detailPage });
    await screen.findByRole("heading", { level: 1, name: "每日推荐" });
    await userEvent.click(await screen.findByRole("button", { name: "歌单操作" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "另存为歌单…" }));
    await waitFor(() => expect(api.requestsTo("GET", queuePath)).toHaveLength(1));
    expect(screen.queryByRole("dialog", { name: "另存为歌单" })).toBeNull();
    expect(api.requestsTo("POST", playlistsPath)).toHaveLength(0);

    const response = respondToPersonal(data, PERSONAL_LISTENER_ID, { method: "GET", path: queuePath });
    await act(async () => { pending.resolve(jsonResponse(response.status, response.body)); });
    const dialog = within(await screen.findByRole("dialog", { name: "另存为歌单" }));
    const expectedName = `每日推荐 ${dailyMixDate}`;
    expect(dialog.getByRole<HTMLInputElement>("textbox", { name: "名字" }).value).toBe(expectedName);
    await userEvent.click(dialog.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "另存为歌单" })).toBeNull());
    expect(api.requestsTo("POST", playlistsPath).map(({ body }) => body)).toEqual([{ name: expectedName, track_ids: trackIds }]);
    const toast = await screen.findByText(`已另存为《${expectedName}》`);
    expect(toast.closest('[role="status"]')?.getAttribute("data-tone")).toBe("success");
  });

  it("另存跳过文件缺失的曲目，并在完成提示中说明少了几首", async () => {
    const { api, seedMixPlaylist, trackIds } = setup();
    seedMixPlaylist(dailyMixTracks(1, 12).map((track, index) => index === 1 ? { ...track, present: false } : track));
    renderApp({ path: detailPage });
    await userEvent.click(await screen.findByRole("button", { name: "歌单操作" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "另存为歌单…" }));
    const dialog = within(await screen.findByRole("dialog", { name: "另存为歌单" }));
    await userEvent.click(dialog.getByRole("button", { name: "保存" }));

    const name = `每日推荐 ${dailyMixDate}`;
    const toast = await screen.findByText(`已另存为《${name}》，1 首文件缺失的没有放进去`);
    expect(toast.closest('[role="status"]')?.getAttribute("data-tone")).toBe("warning");
    expect(screen.queryByRole("dialog", { name: "另存为歌单" })).toBeNull();
    expect(api.requestsTo("GET", queuePath)).toHaveLength(1);
    expect(api.requestsTo("POST", playlistsPath).map(({ body }) => body)).toEqual([
      { name, track_ids: trackIds.filter((_, index) => index !== 1) },
    ]);
  });

  it("歌单网格只给系统歌单加日期签和锁", async () => {
    setup();
    renderApp({ path: "/me/playlists" });
    const grid = within(await screen.findByRole("region", { name: "全部歌单" }));
    const mix = await grid.findByRole("link", { name: /^每日推荐/ });
    expect(mix.getAttribute("href")).toBe(detailPage);
    const date = (await within(mix).findByText("周三")).closest<HTMLElement>("[data-small]");
    if (date === null) throw new Error("缺少每日推荐日期签");
    expect(date.getAttribute("aria-hidden")).toBe("true");
    expect(within(date).getByText("9")).toBeTruthy();
    expect(within(date).getByText("12月")).toBeTruthy();
    expect(within(mix).getByText(readOnlyLabel).parentElement?.querySelector("svg.lucide-lock")).toBeTruthy();

    const ordinary = grid.getByRole("link", { name: /^周末歌单/ });
    expect(ordinary.querySelector("[data-small]")).toBeNull();
    expect(ordinary.querySelector("svg.lucide-lock")).toBeNull();
  });

  it("添加到歌单对话框只列普通歌单", async () => {
    const { ordinary } = setup();
    renderApp({ path: detailPage });
    const row = within(await screen.findByRole("row", { name: /推荐曲目 2/ }));
    await userEvent.click(row.getByRole("button", { name: "更多操作" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "添加到歌单…" }));
    const dialog = within(await screen.findByRole("dialog", { name: "添加到歌单" }));
    const choices = within(await dialog.findByRole("list", { name: "歌单" }));
    expect(choices.getAllByRole("listitem")).toHaveLength(1);
    expect(choices.getByRole("button", { name: new RegExp(ordinary.state.name) })).toBeTruthy();
    expect(choices.queryByText("每日推荐")).toBeNull();
  });
});
