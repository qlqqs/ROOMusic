import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { getDockState, setDockOpen } from "../features/steward/dock-store";
import { stewardKeys } from "../features/steward/query-keys";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { installPersonalApi } from "../test/fake-personal";
import { conversationOf, installStewardApi, settingsOf, type StewardFake } from "../test/fake-steward";
import { PERSONAL_LISTENER_ID, seedPlaylist } from "../test/personal-data";
import { renderApp } from "../test/render-app";

const path = "/me/playlists";
const settingsPath = "/api/v1/me/steward/settings";
const entryName = "用 AI 生成歌单";
const prompt = "帮我生成一个歌单：";
const previousConversation = "00000000-0000-4000-8000-000000000021";

afterEach(() => {
  setDockOpen(false);
  vi.restoreAllMocks();
});

function setup(options: Partial<StewardFake> = {}, withPlaylist = false) {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: "listener" });
  const data = installPersonalApi(api, { session });
  if (withPlaylist) seedPlaylist(data, PERSONAL_LISTENER_ID, { name: "合成周末歌单" });
  const steward = installStewardApi(api, {
    settings: settingsOf({ display_name: "小蓝" }),
    conversations: [conversationOf(previousConversation, { title: "之前的对话" })],
    ...options,
  });
  return { api, steward };
}

const playlistRegion = async () => within(await screen.findByRole("region", { name: "全部歌单" }));
const panel = async () => within(await screen.findByRole("complementary", { name: "小蓝" }));

describe("我的歌单的 AI 生成入口", () => {
  it("成员的管家被停用时，空歌单页不显示入口", async () => {
    const { api } = setup({ disabled: true });
    const { runtime } = renderApp({ path });
    const playlists = await playlistRegion();
    await playlists.findByText("还没有歌单");
    const key = stewardKeys.settings(runtime.session.currentGeneration());
    await waitFor(() => expect(runtime.queryClient.getQueryState(key)?.status).toBe("error"));
    expect(api.requestsTo("GET", settingsPath).length).toBeGreaterThan(0);
    expect(playlists.queryByRole("button", { name: entryName })).toBeNull();
  });

  it("未配置模型时仍能从空状态打开管家的设置引导", async () => {
    setup({ settings: settingsOf({ display_name: "小蓝", endpoint: "", protocol: "", model: "", probe_result: null, probed_at: null }) });
    renderApp({ path });
    const playlists = await playlistRegion();
    await playlists.findByText("还没有歌单");
    await userEvent.click(await playlists.findByRole("button", { name: entryName }));
    const dock = await panel();
    expect(await dock.findByRole("heading", { name: "先接上一个模型" })).toBeTruthy();
    expect(dock.getByRole("link", { name: "前往设置" }).getAttribute("href")).toBe("/settings/agent");
    expect(dock.queryByRole("textbox")).toBeNull();
  });

  it("从已有歌单列表打开当前页的空白对话，预填草稿或建议均不自动发送", async () => {
    const { api, steward } = setup({}, true);
    const { history } = renderApp({ path });
    const playlists = await playlistRegion();
    await playlists.findByRole("link", { name: /合成周末歌单/ });
    await userEvent.click(await playlists.findByRole("button", { name: entryName }));

    const dock = await panel();
    const input = await dock.findByRole<HTMLTextAreaElement>("textbox", { name: "询问小蓝" });
    expect(input.value).toBe(prompt);
    await waitFor(() => expect(document.activeElement).toBe(input));
    expect(history.location.pathname).toBe(path);
    const suggestions = within(dock.getByRole("list", { name: "建议" }));
    expect(suggestions.getAllByRole("listitem")).toHaveLength(4);
    const rainy = "帮我生成一个歌单：下雨天听的安静的歌";
    await userEvent.click(suggestions.getByRole("button", { name: rainy }));
    expect(input.value).toBe(rainy);
    expect(input.selectionStart).toBe(rainy.length);
    expect(api.requestsTo("POST", "/api/v1/me/steward/conversations")).toHaveLength(0);
    expect(steward.runs).toEqual([]);
  });

  it("窄屏整页保留预填和歌单建议，另开普通新对话恢复通用建议", async () => {
    const matchMedia = window.matchMedia;
    vi.spyOn(window, "matchMedia").mockImplementation((query) => ({ ...matchMedia(query), matches: query === "(max-width: 767px)" }));
    const { api, steward } = setup({}, true);
    const { history } = renderApp({ path });
    const playlists = await playlistRegion();
    await userEvent.click(await playlists.findByRole("button", { name: entryName }));

    const conversation = within(await screen.findByRole("region", { name: "对话" }));
    expect((await conversation.findByRole<HTMLTextAreaElement>("textbox", { name: "询问小蓝" })).value).toBe(prompt);
    expect(history.location.pathname).toBe("/steward");
    expect(getDockState().open).toBe(false);
    expect(screen.queryByRole("complementary", { name: "小蓝" })).toBeNull();
    const suggestions = within(conversation.getByRole("list", { name: "建议" }));
    expect(suggestions.getAllByRole("button", { name: /^帮我生成一个歌单：/ })).toHaveLength(4);
    expect(getDockState().newTopic).toBe("playlist");

    await userEvent.click(conversation.getByRole("button", { name: "新对话" }));
    expect(await suggestions.findByRole("button", { name: "最近添加了哪些专辑" })).toBeTruthy();
    expect(suggestions.queryAllByRole("button", { name: /^帮我生成一个歌单：/ })).toHaveLength(0);
    expect(suggestions.getAllByRole("button")).toHaveLength(4);
    expect(getDockState().newTopic).toBeNull();
    expect(api.requestsTo("POST", "/api/v1/me/steward/conversations")).toHaveLength(0);
    expect(steward.runs).toEqual([]);
  });
});
