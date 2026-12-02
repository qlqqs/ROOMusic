import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { decode as d } from "../shared/api";
import { loadApiSample } from "../test/api-samples";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

// 设置 › 账号 › 听歌同步：完整应用，后端是替身，响应取自后端录制的接口样本。

const statusPath = "/api/v1/me/scrobbling";
const keyPath = "/api/v1/admin/scrobbling/lastfm-key";

beforeEach(() => {
  sessionStorage.clear();
  localStorage.clear();
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

type Account = Record<string, unknown>;
const sampleBody = (name: string) => loadApiSample(`scrobbling/${name}`).body as { lastfm: Account; listenbrainz: Account };

function setup(options: { user?: "listener" | "curator"; status?: string } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: options.user ?? "listener" });
  let status = sampleBody(options.status ?? "disconnected");
  api.on("GET", statusPath, () => jsonResponse(200, status));
  return {
    api,
    setStatus: (name: string) => {
      status = sampleBody(name);
    },
  };
}

const group = async () => within((await screen.findByRole("heading", { level: 2, name: "听歌同步" })).closest("section") as HTMLElement);

describe("听歌同步", () => {
  it("未连接：两个服务各有连接按钮，没有断开按钮", async () => {
    setup();
    renderApp({ path: "/settings/account" });
    const section = await group();
    expect(section.getByRole("button", { name: "连接 Last.fm" })).toBeTruthy();
    expect(section.getByRole("button", { name: "连接 ListenBrainz" })).toBeTruthy();
    expect(section.queryByRole("button", { name: /^断开/ })).toBeNull();
    expect(section.queryByRole("button", { name: "Last.fm 应用密钥" })).toBeNull();
  });

  it("已连接：显示对方用户名与已连接，可以断开", async () => {
    setup({ status: "connected" });
    renderApp({ path: "/settings/account" });
    const section = await group();
    expect(section.getByText("mock-lastfm")).toBeTruthy();
    expect(section.getByText("mock-listener")).toBeTruthy();
    expect(section.getAllByText("已连接")).toHaveLength(2);
    expect(section.getByRole("button", { name: "断开 Last.fm" })).toBeTruthy();
    expect(section.getByRole("button", { name: "断开 ListenBrainz" })).toBeTruthy();
  });

  it("待同步：记录（新播放加补发）、红心、歌单分别计数，只列不为零的", async () => {
    setup({ status: "connected" });
    renderApp({ path: "/settings/account" });
    const section = await group();
    expect(section.getByText("待同步 红心 1")).toBeTruthy();
    expect(section.getByText("待同步 记录 1、红心 1、歌单 1")).toBeTruthy();
  });

  it("歌单公开：ListenBrainz 一行有开关，切换后提交并顶部提示；Last.fm 没有", async () => {
    const user = userEvent.setup();
    const { api, setStatus } = setup({ status: "connected" });
    api.on("PUT", `${statusPath}/listenbrainz/settings`, () => {
      setStatus("playlists-public");
      return sampleResponse("scrobbling/playlists-public");
    });
    renderApp({ path: "/settings/account" });
    const section = await group();
    const toggle = section.getByRole("button", { name: "公开同步到 ListenBrainz 的歌单" });
    expect(section.getAllByRole("button", { name: /歌单/ })).toHaveLength(1);
    expect(toggle.getAttribute("aria-pressed")).toBe("false");
    await user.click(toggle);
    expect(await screen.findByText("ListenBrainz 上的歌单已改为公开")).toBeTruthy();
    await waitFor(() => expect(section.getByRole("button", { name: "公开同步到 ListenBrainz 的歌单" }).getAttribute("aria-pressed")).toBe("true"));
    const [request] = api.requestsTo("PUT", `${statusPath}/listenbrainz/settings`);
    expect(request?.body).toEqual({ playlists_public: true });
  });

  it("歌单公开：已断开时提示先连接", async () => {
    const user = userEvent.setup();
    const { api } = setup({ status: "connected" });
    api.on("PUT", `${statusPath}/listenbrainz/settings`, () => sampleResponse("scrobbling/errors/not-connected"));
    renderApp({ path: "/settings/account" });
    const section = await group();
    await user.click(section.getByRole("button", { name: "公开同步到 ListenBrainz 的歌单" }));
    expect(await screen.findByText("ListenBrainz 已经断开，请先连接。")).toBeTruthy();
  });

  it("未连接时没有歌单公开开关", async () => {
    setup();
    renderApp({ path: "/settings/account" });
    const section = await group();
    expect(section.queryByRole("button", { name: "公开同步到 ListenBrainz 的歌单" })).toBeNull();
  });

  it("需要重新连接：说明原因，按钮换成重新连接", async () => {
    setup({ status: "reauth-required" });
    renderApp({ path: "/settings/account" });
    const section = await group();
    // 样本里 Last.fm 的应用密钥被清除后已经不可用：成员只看到说明，没有重新连接的按钮。
    expect(section.getByText("管理员尚未配置，暂时不能同步。")).toBeTruthy();
    expect(section.queryByRole("button", { name: "重新连接 Last.fm" })).toBeNull();
  });

  it("需要重新连接且密钥可用：显示重新连接按钮", async () => {
    const { api } = setup();
    const body = sampleBody("reauth-required");
    api.on("GET", statusPath, () => jsonResponse(200, { ...body, lastfm: { ...body.lastfm, available: true } }));
    renderApp({ path: "/settings/account" });
    const section = await group();
    expect(section.getByText("应用密钥已更换，需要重新连接。")).toBeTruthy();
    expect(section.getByRole("button", { name: "重新连接 Last.fm" })).toBeTruthy();
  });

  it("Last.fm 不可用：成员看到说明，没有连接按钮；管理员有钥匙按钮", async () => {
    setup({ status: "unavailable" });
    const first = renderApp({ path: "/settings/account" });
    let section = await group();
    expect(section.getByText("管理员尚未配置，暂时不能连接。")).toBeTruthy();
    expect(section.queryByRole("button", { name: "连接 Last.fm" })).toBeNull();
    expect(section.queryByRole("button", { name: "Last.fm 应用密钥" })).toBeNull();
    first.view.unmount();

    setup({ user: "curator", status: "unavailable" });
    renderApp({ path: "/settings/account" });
    section = await group();
    expect(section.getByText("还没有应用密钥，点钥匙填写后成员才能连接。")).toBeTruthy();
    expect(section.getByRole("button", { name: "Last.fm 应用密钥" })).toBeTruthy();
  });

  it("连接 ListenBrainz：令牌无效时提示在框下；改对后连接成功，顶部提示用户名", async () => {
    const user = userEvent.setup();
    const { api, setStatus } = setup();
    const bodies: unknown[] = [];
    api.on("PUT", `${statusPath}/listenbrainz`, ({ body, headers }) => {
      bodies.push(body);
      expect(headers.get("Idempotency-Key")).not.toBeNull();
      if (bodies.length === 1) return sampleResponse("scrobbling/errors/invalid-credential");
      setStatus("connected");
      return sampleResponse("scrobbling/connected");
    });
    renderApp({ path: "/settings/account" });
    const section = await group();
    await user.click(section.getByRole("button", { name: "连接 ListenBrainz" }));
    const dialog = await screen.findByRole("dialog", { name: "连接 ListenBrainz" });
    const token = within(dialog).getByLabelText("用户令牌");
    await user.type(token, "wrong-token");
    await user.click(within(dialog).getByRole("button", { name: "连接" }));
    expect(await within(dialog).findByText("令牌无效。")).toBeTruthy();
    await user.clear(token);
    await user.type(token, "right-token");
    await user.click(within(dialog).getByRole("button", { name: "连接" }));
    expect(await screen.findByText("已连接 ListenBrainz：mock-listener")).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: "连接 ListenBrainz" })).toBeNull();
    expect(bodies).toEqual([{ token: "wrong-token" }, { token: "right-token" }]);
  });

  it("自建服务地址被出站策略拒绝：错误留在地址框下", async () => {
    const user = userEvent.setup();
    const { api } = setup();
    const body = d.defineDecoder(d.object({ token: d.string(), base_url: d.string() }));
    let sent: unknown = null;
    api.on("PUT", `${statusPath}/listenbrainz`, (request) => {
      sent = body(request.body);
      return sampleResponse("scrobbling/errors/address-not-allowed");
    });
    renderApp({ path: "/settings/account" });
    await user.click((await group()).getByRole("button", { name: "连接 ListenBrainz" }));
    const dialog = await screen.findByRole("dialog", { name: "连接 ListenBrainz" });
    await user.type(within(dialog).getByLabelText("用户令牌"), "token");
    await user.click(within(dialog).getByRole("button", { name: "自建服务" }));
    const address = within(dialog).getByLabelText("服务地址");
    expect(document.activeElement).toBe(address);
    await user.type(address, "http://192.168.1.2:8100");
    await user.click(within(dialog).getByRole("button", { name: "连接" }));
    expect(await within(dialog).findByText("实例没有放行这个地址，请管理员把它加入管家的出站放行名单。")).toBeTruthy();
    expect(sent).toEqual({ token: "token", base_url: "http://192.168.1.2:8100" });
  });

  it("Last.fm 授权回来：提交 token 与 state，清掉地址参数，顶部提示", async () => {
    const { api, setStatus } = setup();
    api.on("POST", `${statusPath}/lastfm/complete`, () => {
      setStatus("lastfm-complete");
      return sampleResponse("scrobbling/lastfm-complete");
    });
    const { history } = renderApp({ path: "/settings/account?lastfm=callback&state=1764000000.abc_-&token=tok123" });
    expect(await screen.findByText(/^已连接 Last\.fm：/)).toBeTruthy();
    const requests = api.requestsTo("POST", `${statusPath}/lastfm/complete`);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toEqual({ token: "tok123", state: "1764000000.abc_-" });
    await waitFor(() => expect(history.location.search).toBe(""));
    expect(history.location.pathname).toBe("/settings/account");
  });

  it("Last.fm 授权回来但 state 无效：顶部提示失败", async () => {
    const { api } = setup();
    api.on("POST", `${statusPath}/lastfm/complete`, () => sampleResponse("scrobbling/errors/invalid-state"));
    renderApp({ path: "/settings/account?lastfm=callback&state=bad&token=tok" });
    expect(await screen.findByText("没有连接 Last.fm")).toBeTruthy();
    expect(screen.getByText("授权已过期，请重新连接。")).toBeTruthy();
  });

  it("连接 Last.fm：取授权地址后整页跳转", async () => {
    const user = userEvent.setup();
    const { api } = setup();
    api.on("POST", `${statusPath}/lastfm/authorize`, () => sampleResponse("scrobbling/authorize"));
    const assign = vi.fn();
    vi.stubGlobal("location", { ...window.location, assign });
    renderApp({ path: "/settings/account" });
    await user.click((await group()).getByRole("button", { name: "连接 Last.fm" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith(expect.stringMatching(/^https:\/\/www\.last\.fm\/api\/auth\/\?api_key=/)));
  });

  it("断开：确认后删除，状态回到未连接", async () => {
    const user = userEvent.setup();
    const { api, setStatus } = setup({ status: "connected" });
    api.on("DELETE", `${statusPath}/listenbrainz`, () => {
      setStatus("disconnect");
      return sampleResponse("scrobbling/disconnect");
    });
    renderApp({ path: "/settings/account" });
    const section = await group();
    await user.click(section.getByRole("button", { name: "断开 ListenBrainz" }));
    const dialog = await screen.findByRole("dialog", { name: "断开 ListenBrainz？" });
    await user.click(within(dialog).getByRole("button", { name: "断开" }));
    expect(await screen.findByText("已断开 ListenBrainz")).toBeTruthy();
    expect(api.requestsTo("DELETE", `${statusPath}/listenbrainz`)).toHaveLength(1);
  });

  it("管理员保存应用密钥：两项都要填，保存后关掉对话框并重读状态", async () => {
    const user = userEvent.setup();
    const { api, setStatus } = setup({ user: "curator", status: "unavailable" });
    api.on("GET", keyPath, () => sampleResponse("scrobbling/key-missing"));
    const sent: unknown[] = [];
    api.on("PUT", keyPath, ({ body }) => {
      sent.push(body);
      setStatus("disconnected");
      return sampleResponse("scrobbling/key-custom");
    });
    renderApp({ path: "/settings/account" });
    await user.click((await group()).getByRole("button", { name: "Last.fm 应用密钥" }));
    const dialog = await screen.findByRole("dialog", { name: "Last.fm 应用密钥" });
    expect(await within(dialog).findByText("还没有密钥，成员暂时不能连接 Last.fm。")).toBeTruthy();
    await user.type(within(dialog).getByLabelText("API key"), "key-1234");
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    expect(within(dialog).getByText("请填写 shared secret。")).toBeTruthy();
    await user.type(within(dialog).getByLabelText("Shared secret"), "secret-5678");
    await user.click(within(dialog).getByRole("button", { name: "保存" }));
    expect(await screen.findByText("已保存 Last.fm 应用密钥")).toBeTruthy();
    expect(sent).toEqual([{ api_key: "key-1234", shared_secret: "secret-5678" }]);
    expect(await (await group()).findByRole("button", { name: "连接 Last.fm" })).toBeTruthy();
  });
});
