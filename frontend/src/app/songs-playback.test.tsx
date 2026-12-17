import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { decodeSongQueue, type SongQueueDTO } from "../features/catalog/api/songs/decoders";
import { playerTrackOfSummary } from "../features/player";
import { sampleBody } from "../test/api-samples";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { FakeAudio } from "../test/fake-audio";
import { fakeZoneServer, type FakeZoneServer } from "../test/fake-zones";
import { jsonResponse } from "../test/http";
import { renderApp } from "../test/render-app";
import { songVersionsPage } from "../test/song-data";

const zones = vi.hoisted(() => ({ server: undefined as FakeZoneServer | undefined }));
vi.mock("../features/player/zones/api", async (original) => {
  const { delegatingZoneApi } = await import("../test/fake-zones");
  return {
    ...await original<typeof import("../features/player/zones/api")>(),
    browserZoneApi: delegatingZoneApi(() => {
      if (zones.server === undefined) throw new Error("缺少播放区替身");
      return zones.server;
    }),
  };
});

const queuePath = "/api/v1/tracks/queue";
const queueSample = decodeSongQueue(sampleBody("tracks/queue-list"));
// 后端样本使用合成来源 physical。播放用例指定扫描器和播放能力表共同使用的 FLAC 来源。
const tracks = queueSample.items.map((item) => ({ ...item, source: { ...item.source, source_kind: "flac_vorbis_comment" } }));
const queue = { ...queueSample, items: tracks };
const trackIds = tracks.map((item) => item.track_id);
const notifications = () => within(screen.getByRole("region", { name: "提示" }));

beforeEach(() => {
  vi.stubGlobal("Audio", class { constructor() { return new FakeAudio(); } });
  sessionStorage.clear();
});

function setup() {
  const server = fakeZoneServer();
  server.register(tracks.map(playerTrackOfSummary));
  zones.server = server;
  const api = installFakeApi();
  installFakeSession(api, { current: "listener" });
  api.on("GET", "/api/v1/tracks", () => jsonResponse(200, { ...songVersionsPage(), items: tracks }));
  const queries = () => api.requestsTo("GET", queuePath).map(({ path }) => new URL(path, "http://test").searchParams);
  return { api, server, queries };
}

async function readyButton(name: string) {
  const button = await screen.findByRole<HTMLButtonElement>("button", { name });
  await waitFor(() => expect(button.disabled).toBe(false));
  return button;
}

describe("歌曲页头播放", () => {
  it("播放全部按当前筛选和排序取候选，替换队列并在顶部提示结果", async () => {
    const { api, server, queries } = setup();
    api.on("GET", queuePath, () => jsonResponse(200, queue));
    renderApp({ path: "/songs?q=Light&sort=artist" });
    const playAll = await readyButton("播放全部");
    const table = await screen.findByRole("table", { name: "歌曲" });
    const [rowPlay] = within(table).getAllByRole("button", { name: "播放 First Light" });
    if (rowPlay === undefined) throw new Error("缺少行内播放按钮");
    await userEvent.click(rowPlay);
    await waitFor(() => expect(server.queueIds()).toEqual(trackIds.slice(0, 1)));
    expect(queries()).toHaveLength(0);

    await userEvent.click(playAll);
    expect((await notifications().findByRole("status")).textContent).toContain("已选择 2 首。");
    expect(queries().map((query) => Object.fromEntries(query))).toEqual([{ q: "Light", sort: "artist", order: "list" }]);
    await waitFor(() => expect(server.queueIds()).toEqual(trackIds));
  });

  it("每次随机播放发送新 seed，保留服务端返回的队列顺序", async () => {
    const { api, server, queries } = setup();
    api.on("GET", queuePath, ({ path }) => {
      const seed = new URL(path, "http://test").searchParams.get("seed");
      const items = queries().length === 1 ? [...tracks].reverse() : tracks;
      return jsonResponse(200, { ...queue, order: "random", seed, items });
    });
    renderApp({ path: "/songs?q=Light&sort=added_at_desc" });
    await userEvent.click(await readyButton("随机播放"));
    await waitFor(() => expect(server.queueIds()).toEqual([...trackIds].reverse()));
    await userEvent.click(await readyButton("随机播放"));
    await waitFor(() => expect(server.queueIds()).toEqual(trackIds));

    const requests = queries().map((query) => Object.fromEntries(query));
    expect(requests).toEqual(Array.from({ length: 2 }, () => ({
      q: "Light", sort: "added_at_desc", order: "random", seed: expect.stringMatching(/^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/i),
    })));
    expect(new Set(requests.map((query) => query["seed"])).size).toBe(2);
  });

  it("截断的候选在顶部提示上限和无法播放的数目", async () => {
    const { api, server } = setup();
    const [first] = tracks;
    if (first === undefined) throw new Error("缺少队列样本曲目");
    const unsupported = Array.from({ length: 9_998 }, (_, index) => ({
      ...first,
      track_id: `00000000-0000-4000-8000-d${String(index).padStart(11, "0")}`,
      source: { ...first.source, codec: null },
    }));
    const truncated: SongQueueDTO = { ...queue, items: [...tracks, ...unsupported], total: 10_001, returned: 10_000, truncated: true };
    api.on("GET", queuePath, () => jsonResponse(200, truncated));
    renderApp({ path: "/songs" });
    await userEvent.click(await readyButton("播放全部"));
    const status = await notifications().findByRole("status");
    expect(status.textContent).toContain("已选择 2 首。已跳过 9,998 首无法在此播放。歌曲较多，本次最多播放 10,000 首。");
    await waitFor(() => expect(server.queueIds()).toEqual(trackIds));
  });

  it("读取失败在顶部提示重试，成功前不发送播放命令", async () => {
    const { api, server, queries } = setup();
    api.on("GET", queuePath, () => jsonResponse(500, { error: { code: "internal_error", message: "读取失败" }, request_id: "song-queue-error" }));
    renderApp({ path: "/songs?q=Light&sort=artist" });
    await userEvent.click(await readyButton("播放全部"));
    const failure = await notifications().findByRole("alert");
    expect(failure.textContent).toContain("无法加载曲目");
    expect(server.commands.filter(({ command }) => command === "play_tracks")).toHaveLength(0);

    api.on("GET", queuePath, () => jsonResponse(200, queue));
    await userEvent.click(within(failure).getByRole("button", { name: "重试" }));
    expect((await notifications().findByRole("status")).textContent).toContain("已选择 2 首。");
    expect(notifications().queryByRole("alert")).toBeNull();
    expect(queries().map((query) => Object.fromEntries(query))).toEqual([
      { q: "Light", sort: "artist", order: "list" }, { q: "Light", sort: "artist", order: "list" },
    ]);
    await waitFor(() => expect(server.queueIds()).toEqual(trackIds));
  });
});
