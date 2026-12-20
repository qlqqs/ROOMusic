import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { decode as d } from "../shared/api";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const keysPath = "/api/v1/me/subsonic/api-keys";
const secretPath = /^\/api\/v1\/me\/subsonic\/api-keys\/[^/]+\/secret$/;
const keyPath = /^\/api\/v1\/me\/subsonic\/api-keys\/[^/]+$/;
const nameBody = d.defineDecoder(d.object({ name: d.string() }));

type Key = { id: string; name: string; created_at: string; last_used_at: string | null };

const phone: Key = { id: "00000000-0000-4000-8000-000000000001", name: "手机", created_at: "2026-11-01T00:00:00Z", last_used_at: "2026-11-20T08:30:00Z" };
const desktop: Key = { id: "00000000-0000-4000-8000-000000000002", name: "桌面", created_at: "2026-11-02T00:00:00Z", last_used_at: null };
const secrets: Record<string, string> = { [phone.id]: "phone-secret-value", [desktop.id]: "desktop-secret-value" };

/** 密钥接口的替身：列表（无明文）、生成（返回明文）、取回、吊销。 */
function setup(keys: Key[] = [phone, desktop]) {
  const api = installFakeApi();
  installFakeSession(api, { current: "listener" });
  const state = { keys: [...keys] };
  api.on("GET", "/api/v1/me/subsonic", () => jsonResponse(200, { enabled: true, ready: true, username: "listener", jukebox_zone_id: null }));
  api.on("GET", keysPath, () => jsonResponse(200, { items: state.keys }));
  api.on("POST", keysPath, ({ body }) => {
    const created: Key = { id: "00000000-0000-4000-8000-000000000003", name: nameBody(body).name, created_at: "2026-12-02T00:00:00Z", last_used_at: null };
    secrets[created.id] = "new-secret-value";
    state.keys = [created, ...state.keys];
    return jsonResponse(201, { ...created, secret: "new-secret-value" });
  });
  api.on("GET", secretPath, (request) => {
    const id = request.path.split("/").at(-2) ?? "";
    if (!state.keys.some((key) => key.id === id)) return jsonResponse(404, { error: { code: "not_found", message: "密钥不存在。" }, request_id: "r" });
    return jsonResponse(200, { secret: secrets[id] });
  });
  api.on("DELETE", keyPath, (request) => {
    state.keys = state.keys.filter((key) => !request.path.endsWith(key.id));
    return new Response(null, { status: 204 });
  });
  return { api, state };
}

const clientsGroup = async () => within((await screen.findByRole("heading", { level: 2, name: "第三方客户端" })).closest("section") as HTMLElement);

afterEach(() => vi.restoreAllMocks());

describe("第三方客户端：API 密钥", () => {
  it("列出每把密钥的名称、创建与上次使用时间；列表里没有明文", async () => {
    setup();
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    expect(await group.findByText("手机")).toBeTruthy();
    expect(group.getByText("桌面")).toBeTruthy();
    expect(group.getByText(/创建于 2026-11-02 · 从未使用/)).toBeTruthy();
    expect(group.getByText(/上次使用/)).toBeTruthy();
    expect(group.getByRole("button", { name: "复制密钥 手机" })).toBeTruthy();
    expect(group.getByRole("button", { name: "吊销密钥 桌面" })).toBeTruthy();
    expect(document.body.textContent).not.toContain("phone-secret-value");
  });

  it("没有密钥时只有新建入口", async () => {
    setup([]);
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    expect(await group.findByRole("button", { name: "新建 API 密钥" })).toBeTruthy();
    expect(group.queryByRole("button", { name: /^复制密钥/ })).toBeNull();
  });

  it("新建：名称为空时留在表单；创建后显示密钥并能复制，列表多出一行", async () => {
    const user = userEvent.setup();
    const { api } = setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    await user.click(await group.findByRole("button", { name: "新建 API 密钥" }));
    const dialog = await screen.findByRole("dialog", { name: "新建 API 密钥" });
    await user.click(within(dialog).getByRole("button", { name: "创建" }));
    expect(within(dialog).getByText("名称需为 1 到 64 个字符。")).toBeTruthy();
    expect(api.requestsTo("POST", keysPath)).toHaveLength(0);

    await user.type(within(dialog).getByRole("textbox", { name: "名称" }), " 平板 ");
    await user.click(within(dialog).getByRole("button", { name: "创建" }));
    const shown = await screen.findByRole("dialog", { name: "密钥“平板”已创建" });
    expect(nameBody(api.requestsTo("POST", keysPath)[0]?.body).name).toBe("平板");
    expect((within(shown).getByRole("textbox", { name: "密钥" }) as HTMLInputElement).value).toBe("new-secret-value");
    await user.click(within(shown).getByRole("button", { name: "复制密钥" }));
    expect(writeText).toHaveBeenCalledWith("new-secret-value");
    expect(within(shown).getByRole("button", { name: "已复制密钥" })).toBeTruthy();

    await user.click(within(shown).getByRole("button", { name: "完成" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(await group.findByText("平板")).toBeTruthy();
  });

  it("复制已有的密钥：每次现取明文写进剪贴板，图标换成对勾", async () => {
    const user = userEvent.setup();
    const { api } = setup();
    const writeText = vi.spyOn(navigator.clipboard, "writeText").mockResolvedValue(undefined);
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    await user.click(await group.findByRole("button", { name: "复制密钥 手机" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("phone-secret-value"));
    expect(await group.findByRole("button", { name: "已复制密钥 手机" })).toBeTruthy();
    await user.click(group.getByRole("button", { name: "复制密钥 桌面" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("desktop-secret-value"));
    expect(api.requestsTo("GET", secretPath)).toHaveLength(2);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("剪贴板写入被拒时，改为在对话框里显示密钥", async () => {
    const user = userEvent.setup();
    setup();
    vi.spyOn(navigator.clipboard, "writeText").mockRejectedValue(new DOMException("剪贴板权限被拒绝", "NotAllowedError"));
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    await user.click(await group.findByRole("button", { name: "复制密钥 手机" }));
    const dialog = await screen.findByRole("dialog", { name: "密钥“手机”" });
    expect((within(dialog).getByRole("textbox", { name: "密钥" }) as HTMLInputElement).value).toBe("phone-secret-value");
    await user.click(within(dialog).getByRole("button", { name: "完成" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("没有剪贴板接口时直接在对话框里显示，对话框里也没有复制图标", async () => {
    const user = userEvent.setup();
    setup();
    const clipboardHost: { readonly clipboard: Clipboard | undefined } = navigator;
    vi.spyOn(clipboardHost, "clipboard", "get").mockReturnValue(undefined);
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    await user.click(await group.findByRole("button", { name: "复制密钥 桌面" }));
    const dialog = await screen.findByRole("dialog", { name: "密钥“桌面”" });
    expect((within(dialog).getByRole("textbox", { name: "密钥" }) as HTMLInputElement).value).toBe("desktop-secret-value");
    expect(within(dialog).queryByRole("button", { name: "复制密钥" })).toBeNull();
  });

  it("吊销：先确认，确认后这一行消失并弹出结果；取消则不发请求", async () => {
    const user = userEvent.setup();
    const { api } = setup();
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    await user.click(await group.findByRole("button", { name: "吊销密钥 桌面" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "取消" }));
    expect(api.requestsTo("DELETE", keyPath)).toHaveLength(0);

    await user.click(group.getByRole("button", { name: "吊销密钥 桌面" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "吊销密钥" }));
    expect(await screen.findByText("已吊销密钥“桌面”，使用它的客户端将无法登录")).toBeTruthy();
    await waitFor(() => expect(group.queryByText("桌面")).toBeNull());
    expect(api.requestsTo("DELETE", keyPath)[0]?.path).toContain(desktop.id);
  });

  it("复制时密钥已被别处吊销：提示失败并刷新列表", async () => {
    const user = userEvent.setup();
    const { state } = setup();
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    await group.findByText("手机");
    state.keys = state.keys.filter((key) => key.id !== phone.id);
    await user.click(group.getByRole("button", { name: "复制密钥 手机" }));
    expect(await screen.findByText("此密钥已吊销，列表已刷新。")).toBeTruthy();
    await waitFor(() => expect(group.queryByText("手机")).toBeNull());
  });

  it("改密成功后重读密钥列表：服务端作废的密钥从列表消失", async () => {
    const user = userEvent.setup();
    const { api, state } = setup();
    renderApp({ path: "/settings/account" });
    const group = await clientsGroup();
    await group.findByText("手机");
    const reads = api.requestsTo("GET", keysPath).length;
    // 后端改密时删掉这个账号的全部密钥（D2）。
    api.on("POST", "/api/v1/auth/password", () => {
      state.keys = [];
      return sampleResponse("auth/password-changed");
    });
    await user.click(screen.getByRole("button", { name: "修改密码" }));
    const dialog = within(await screen.findByRole("dialog", { name: "修改密码" }));
    await user.type(dialog.getByLabelText("当前密码"), "listener-password");
    await user.type(dialog.getByLabelText("新密码"), "new account password");
    await user.type(dialog.getByLabelText("确认新密码"), "new account password");
    await user.click(dialog.getByRole("button", { name: "修改密码" }));
    await dialog.findByRole("button", { name: "完成" });
    await waitFor(() => expect(api.requestsTo("GET", keysPath).length).toBeGreaterThan(reads));
    await waitFor(() => expect(group.queryByText("手机")).toBeNull());
    expect(group.queryByText("桌面")).toBeNull();
  });
});
