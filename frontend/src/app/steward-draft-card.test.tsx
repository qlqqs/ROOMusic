import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { TrackSummaryDTO } from "../features/catalog/api/track-summary";
import { decode as d } from "../shared/api";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { FakeAudio } from "../test/fake-audio";
import { installPersonalApi } from "../test/fake-personal";
import { conversationOf, installStewardApi, storedMessage, type FakeConversation } from "../test/fake-steward";
import { fakeZoneServer, type FakeZoneServer } from "../test/fake-zones";
import { jsonResponse } from "../test/http";
import { personalTrack, seedPersonalTracks } from "../test/personal-data";
import { renderApp } from "../test/render-app";
import { draftOutput, draftPlaylistId, draftTitle } from "../test/steward-draft-data";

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

const conversationId = "00000000-0000-4000-8000-000000000021";
const chatPath = `/steward/${conversationId}`;
const summariesPath = "/api/v1/tracks/summaries";
const playlistsPath = "/api/v1/me/playlists";
const savedKeyOf = (draftId: string) => `roomusic:steward-draft-saved:${draftId}:1`;
const savedKey = savedKeyOf(draftPlaylistId);
const summaryInput = d.defineDecoder(d.object({ track_ids: d.array(d.uuid(), { max: 1_000 }) }));
const titleOf = (number: number) => `合成曲目 ${number}`;
const track = (number: number) => personalTrack(number, {
  title: titleOf(number),
  present: true,
  source: { source_kind: "flac_vorbis_comment", codec: "flac", bit_depth: 16, sample_rate: 44100, channels: 2, bitrate: null },
});
const idsOf = (items: readonly TrackSummaryDTO[]) => items.map((item) => item.track_id);
const cardName = (version: number) => `${draftTitle} 第 ${version} 版`;
const cardOf = (version: number) => screen.findByRole("region", { name: cardName(version) });

beforeEach(() => {
  zones.server = fakeZoneServer();
  localStorage.removeItem(savedKey);
  vi.stubGlobal("Audio", class { constructor() { return new FakeAudio(); } });
});

afterEach(() => {
  vi.restoreAllMocks();
  localStorage.removeItem(savedKey);
});

function draftTurn(version: number, tracks: readonly TrackSummaryDTO[], draftId = draftPlaylistId) {
  const start = (version - 1) * 4 + 1;
  const callId = `call-${version}`;
  const output = draftOutput(idsOf(tracks), draftId);
  const input = { title: output.title, note: output.note, track_ids: output.track_ids, ...(version === 1 ? {} : { draft_id: output.draft_id }) };
  return [
    storedMessage(start, "user", [{ type: "text", text: version === 1 ? "来一份安静歌单" : "调整这份歌单" }]),
    storedMessage(start + 1, "assistant", [
      { type: "tool_call", tool_call: { id: callId, name: "draft_playlist", arguments: input } },
    ], [
      { id: `00000000-0000-4000-8000-0000000000a${version}`, name: "draft_playlist", input, output, status: "succeeded", truncated: false, untrusted: true, error_code: null, duration_ms: 25 },
    ]),
    storedMessage(start + 2, "tool", [{ type: "tool_result", tool_result: { call_id: callId, content: JSON.stringify(output), is_error: false } }]),
    storedMessage(start + 3, "assistant", [{ type: "text", text: `第 ${version} 份歌单已准备好。` }]),
  ];
}

const defaultTracks = [track(7), track(2), track(4), track(1), track(5), track(6), track(3), track(8)];

function setup({ versions = [defaultTracks], catalog = versions.flat(), otherConversations = [] }: {
  versions?: readonly (readonly TrackSummaryDTO[])[];
  catalog?: readonly TrackSummaryDTO[];
  otherConversations?: readonly FakeConversation[];
} = {}) {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: "listener" });
  installStewardApi(api, {
    conversations: [
      conversationOf(conversationId, { messages: versions.flatMap((tracks, index) => draftTurn(index + 1, tracks)) }),
      ...otherConversations,
    ],
  });
  seedPersonalTracks(installPersonalApi(api, { session }), catalog);
  const byId = new Map(catalog.map((item) => [item.track_id, item]));
  api.on("POST", summariesPath, ({ body }) => {
    const ids = summaryInput(body).track_ids;
    return jsonResponse(200, { items: ids.flatMap((id) => byId.get(id) ?? []) });
  });
  return api;
}

describe("管家歌单草稿卡", () => {
  it("首版在回答之后显示，无改动标记，前六首可展开和收起", async () => {
    const api = setup();
    renderApp({ path: chatPath });
    const card = await cardOf(1);
    const draft = within(card);
    const answer = screen.getByText("第 1 份歌单已准备好。");
    expect(answer.compareDocumentPosition(card) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(draft.getByText("8 首，16 分钟")).toBeTruthy();
    expect(draft.queryByLabelText(/^相比第/)).toBeNull();

    const expand = await draft.findByRole("button", { name: "显示其余 2 首" });
    expect(expand.getAttribute("aria-expanded")).toBe("false");
    const preview = draft.getAllByRole("listitem");
    expect(preview).toHaveLength(6);
    expect(preview.map((row) => within(row).getByText(/^合成曲目 /).textContent)).toEqual(defaultTracks.slice(0, 6).map((item) => item.title));
    expect(draft.queryByText(titleOf(8))).toBeNull();
    await userEvent.click(expand);
    expect(draft.getAllByRole("listitem")).toHaveLength(8);
    expect(draft.getByText(titleOf(8))).toBeTruthy();
    await userEvent.click(draft.getByRole("button", { name: "收起" }));
    expect(draft.getAllByRole("listitem")).toHaveLength(6);
    expect(api.requestsTo("POST", summariesPath).map(({ body }) => body)).toEqual([{ track_ids: idsOf(defaultTracks) }]);
  });

  it("新版显示增删数量和对应曲目，旧版默认收起且可展开", async () => {
    const first = [track(1), track(2), track(3)];
    const second = [track(2), track(4), track(5), track(3)];
    const api = setup({ versions: [first, second] });
    renderApp({ path: chatPath });
    const draft = within(await cardOf(2));
    const history = screen.getByRole("button", { name: `${draftTitle}：第 1 版，已更新为第 2 版` });
    expect(history.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("region", { name: cardName(1) })).toBeNull();
    const count = draft.getByLabelText("相比第 1 版加了 2 首、去了 1 首");
    expect(within(count).getByText("+2")).toBeTruthy();
    expect(within(count).getByText("−1")).toBeTruthy();

    const delta = await draft.findByRole("button", { name: "相比第 1 版" });
    const diff = document.getElementById(delta.getAttribute("aria-controls") ?? "");
    if (diff === null) throw new Error("缺少草稿改动列表");
    expect(delta.getAttribute("aria-expanded")).toBe("true");
    const [removed, ...added] = within(diff).getAllByRole("listitem");
    expect(removed?.getAttribute("data-kind")).toBe("del");
    expect(removed?.textContent).toContain(titleOf(1));
    expect(added.map((row) => row.getAttribute("data-kind"))).toEqual(["add", "add"]);
    expect(added[0]?.textContent).toContain(titleOf(4));
    expect(added[1]?.textContent).toContain(titleOf(5));
    expect(api.requestsTo("POST", summariesPath).map(({ body }) => body)).toEqual([
      { track_ids: [...new Set([...idsOf(second), ...idsOf(first)])] },
    ]);
    await userEvent.click(delta);
    expect(delta.getAttribute("aria-expanded")).toBe("false");
    expect(draft.queryByText(titleOf(1))).toBeNull();
    expect(draft.getByText(titleOf(4))).toBeTruthy();

    await userEvent.click(history);
    expect(history.getAttribute("aria-expanded")).toBe("true");
    const old = within(await cardOf(1));
    expect(await old.findByText(titleOf(1))).toBeTruthy();
    await userEvent.click(history);
    expect(screen.queryByRole("region", { name: cardName(1) })).toBeNull();
  });

  it("摘要读取失败时提示原因并允许重试", async () => {
    const api = setup();
    api.on("POST", summariesPath, () => jsonResponse(500, { error: { code: "internal_error", message: "摘要读取失败" }, request_id: "draft-summary-error" }));
    renderApp({ path: chatPath });
    const draft = within(await cardOf(1));
    const alert = within(await draft.findByRole("alert"));
    expect(alert.getByText("无法加载草稿里的曲目")).toBeTruthy();
    expect(draft.getByRole<HTMLButtonElement>("button", { name: "保存为歌单" }).disabled).toBe(true);

    api.on("POST", summariesPath, () => jsonResponse(200, { items: defaultTracks }));
    await userEvent.click(alert.getByRole("button", { name: "重试" }));
    expect(await draft.findByText(titleOf(7))).toBeTruthy();
    expect(draft.queryByRole("alert")).toBeNull();
    expect(api.requestsTo("POST", summariesPath)).toHaveLength(2);
  });

  it.each([
    { name: "播放", command: `播放《${draftTitle}》`, message: "正在播放草稿里的 2 首，跳过了 2 首不能播放的", append: false },
    { name: "加入队列", command: `把《${draftTitle}》加入队列`, message: "已把 2 首加入队列，跳过了 2 首不能播放的", append: true },
  ])("$name 只提交可播放曲目并提示跳过数量", async ({ command, message, append }) => {
    const playable = [track(8), track(2)];
    const [first, last] = playable;
    if (first === undefined || last === undefined) throw new Error("缺少可播放曲目");
    const unsupported = track(4);
    const tracks = [first, { ...unsupported, source: { ...unsupported.source, codec: "unknown" } }, { ...track(3), present: false }, last];
    setup({ versions: [tracks] });
    const server = zones.server;
    if (server === null) throw new Error("缺少播放区替身");
    const old = "00000000-0000-4000-8000-000000000022";
    await server.api.sendZoneCommand(server.zone().zoneId, { command: "enqueue", track_ids: [old] });
    renderApp({ path: chatPath });
    const draft = within(await cardOf(1));
    const button = draft.getByRole<HTMLButtonElement>("button", { name: command });
    await waitFor(() => expect(button.disabled).toBe(false));
    await userEvent.click(button);
    expect(await screen.findByText(message)).toBeTruthy();
    await waitFor(() => expect(server.queueIds()).toEqual(append ? [old, ...idsOf(playable)] : idsOf(playable)));
    if (!append) expect(server.zone().current?.track.trackId).toBe(first.track_id);
  });

  it("保存按草稿顺序提交，重新挂载后仍显示已保存及链接", async () => {
    const api = setup();
    const { view, runtime } = renderApp({ path: chatPath });
    const draft = within(await cardOf(1));
    const save = draft.getByRole<HTMLButtonElement>("button", { name: "保存为歌单" });
    await waitFor(() => expect(save.disabled).toBe(false));
    await userEvent.click(save);
    const dialog = within(await screen.findByRole("dialog", { name: "保存为歌单" }));
    expect(dialog.getByRole<HTMLInputElement>("textbox", { name: "名字" }).value).toBe(draftTitle);
    await userEvent.click(dialog.getByRole("button", { name: "保存为歌单" }));
    expect(await draft.findByText("已保存为")).toBeTruthy();
    const href = draft.getByRole("link", { name: draftTitle }).getAttribute("href");
    expect(href).toMatch(/^\/me\/playlists\/[0-9a-f-]{36}$/);
    expect(api.requestsTo("POST", playlistsPath).map(({ body }) => body)).toEqual([{ name: draftTitle, track_ids: idsOf(defaultTracks) }]);
    expect(JSON.parse(localStorage.getItem(savedKey) ?? "null")).toEqual({ name: draftTitle, id: href?.split("/").at(-1) });

    view.unmount();
    runtime.dispose();
    renderApp({ path: chatPath });
    const refreshed = within(await cardOf(1));
    expect(refreshed.getByText("已保存为")).toBeTruthy();
    expect(refreshed.getByRole("link", { name: draftTitle }).getAttribute("href")).toBe(href);
    expect(refreshed.queryByRole("button", { name: "保存为歌单" })).toBeNull();
    expect(api.requestsTo("POST", playlistsPath)).toHaveLength(1);
  });

  it("摘要缺少草稿曲目的 ID 时提示已不在曲库的数量", async () => {
    const tracks = [track(1), track(2), track(3)];
    setup({ versions: [tracks], catalog: tracks.filter((_, index) => index !== 1) });
    renderApp({ path: chatPath });
    const draft = within(await cardOf(1));
    expect(await draft.findByText("1 首已不在曲库里")).toBeTruthy();
    expect(draft.getAllByRole("listitem")).toHaveLength(2);
    expect(draft.queryByText(titleOf(2))).toBeNull();
  });

  it("不同对话复用模型调用标识时，已保存链接和摘要只属于各自草稿", async () => {
    const otherId = "00000000-0000-4000-8000-000000000022";
    const otherDraftId = "00000000-0000-4000-8000-000000000098";
    const otherTrack = track(21);
    const api = setup({
      catalog: [...defaultTracks, otherTrack],
      otherConversations: [conversationOf(otherId, { messages: draftTurn(1, [otherTrack], otherDraftId) })],
    });
    const { runtime } = renderApp({ path: chatPath });
    const draft = within(await cardOf(1));
    const save = draft.getByRole<HTMLButtonElement>("button", { name: "保存为歌单" });
    await waitFor(() => expect(save.disabled).toBe(false));
    await userEvent.click(save);
    const dialog = within(await screen.findByRole("dialog", { name: "保存为歌单" }));
    await userEvent.click(dialog.getByRole("button", { name: "保存为歌单" }));
    expect(await draft.findByRole("link", { name: draftTitle })).toBeTruthy();
    expect(localStorage.getItem(savedKey)).not.toBeNull();

    await act(async () => {
      await runtime.router.navigate({ to: "/steward/$conversationId", params: { conversationId: otherId } });
    });
    const other = within(await cardOf(1));
    expect(await other.findByText(otherTrack.title)).toBeTruthy();
    expect(other.queryByRole("link", { name: draftTitle })).toBeNull();
    expect(other.getByRole<HTMLButtonElement>("button", { name: "保存为歌单" }).disabled).toBe(false);
    expect(localStorage.getItem(savedKeyOf(otherDraftId))).toBeNull();
    expect(api.requestsTo("POST", summariesPath).map(({ body }) => body)).toEqual([
      { track_ids: idsOf(defaultTracks) },
      { track_ids: [otherTrack.track_id] },
    ]);
  });

  it("浏览器拒绝写入保存记录时，本页仍显示已保存", async () => {
    const write = Storage.prototype.setItem;
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(function (this: Storage, key, value) {
      if (key === savedKey) throw new DOMException("测试保存记录不可写", "QuotaExceededError");
      write.call(this, key, value);
    });
    const api = setup();
    renderApp({ path: chatPath });
    const draft = within(await cardOf(1));
    const save = draft.getByRole<HTMLButtonElement>("button", { name: "保存为歌单" });
    await waitFor(() => expect(save.disabled).toBe(false));
    await userEvent.click(save);
    const dialog = within(await screen.findByRole("dialog", { name: "保存为歌单" }));
    await userEvent.click(dialog.getByRole("button", { name: "保存为歌单" }));
    expect(await draft.findByText("已保存为")).toBeTruthy();
    expect(draft.getByRole("link", { name: draftTitle })).toBeTruthy();
    expect(localStorage.getItem(savedKey)).toBeNull();
    expect(api.requestsTo("POST", playlistsPath)).toHaveLength(1);
  });
});
