import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { newPasswordRuleMessage } from "../features/auth/account-rules";
import { stewardKeys } from "../features/steward/query-keys";
import { subsonicKeys } from "../features/subsonic/query-keys";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";
import { FakeAudio } from "../test/fake-audio";

beforeEach(() => { vi.stubGlobal("Audio", class { constructor() { return new FakeAudio(); } }); });

const passwordPath = "/api/v1/auth/password";
const oldPassword = "listener-password";
const newPassword = "new account password";

async function openPasswordChange(current: "listener" | "curator" = "listener") {
  const api = installFakeApi();
  const session = installFakeSession(api, { current });
  installOverviewApi(api);
  const channel = { notifyChanged: vi.fn(), onChanged: () => () => undefined, close: vi.fn() };
  const rendered = renderApp({ path: "/settings/account", channel });
  await screen.findByRole("heading", { level: 1, name: "账号" });
  const trigger = screen.getByRole("button", { name: "修改密码" });
  await userEvent.click(trigger);
  const dialogElement = await screen.findByRole("dialog", { name: "修改密码" });
  return { api, session, channel, ...rendered, trigger, dialogElement, dialog: within(dialogElement) };
}

type Context = Awaited<ReturnType<typeof openPasswordChange>>;

async function fill(context: Context, current: string | null = oldPassword, password = newPassword, confirmation = password) {
  if (current !== null) {
    const input = context.dialog.getByLabelText<HTMLInputElement>("当前密码");
    await userEvent.clear(input);
    if (current) await userEvent.type(input, current);
  }
  for (const [label, value] of [["新密码", password], ["确认新密码", confirmation]] as const) {
    const input = context.dialog.getByLabelText<HTMLInputElement>(label);
    await userEvent.clear(input);
    if (value) await userEvent.type(input, value);
  }
}

const submit = (context: Context) => userEvent.click(context.dialog.getByRole("button", { name: "修改密码" }));

function expectFieldError(context: Context, label: string, message: string) {
  const input = context.dialog.getByLabelText(label);
  expect(input.getAttribute("aria-invalid")).toBe("true");
  const descriptions = input.getAttribute("aria-describedby")?.split(" ").map((id) => document.getElementById(id)?.textContent).join(" ");
  expect(descriptions).toContain(message);
  expect(document.activeElement).toBe(input);
}

/** 成功后留在对话框里：结果只读一次，焦点交给唯一的“完成”按钮。 */
async function expectPasswordChanged(context: Context) {
  const done = await context.dialog.findByRole<HTMLButtonElement>("button", { name: "完成" });
  expect(screen.getByRole("dialog", { name: "修改密码" })).toBe(context.dialogElement);
  expect(context.dialog.getByRole("heading", { level: 2, name: "修改密码" })).toBeTruthy();
  const result = context.dialog.getByText("密码已修改。");
  expect(screen.getAllByText("密码已修改。")).toEqual([result]);
  expect(result.closest("dialog")).toBe(context.dialogElement);
  expect(context.dialog.queryByRole("status")).toBeNull();
  expect(context.dialog.queryByRole("alert")).toBeNull();
  expect(result.closest('[role="status"], [aria-live]')).toBeNull();
  expect(context.dialog.getAllByRole("button")).toEqual([done]);
  expect(done.disabled).toBe(false);
  const describedBy = done.getAttribute("aria-describedby");
  expect(describedBy).toBeTruthy();
  expect(describedBy?.split(" ").map((id) => document.getElementById(id))).toContain(result);
  await waitFor(() => expect(document.activeElement).toBe(done));
  for (const label of ["当前密码", "新密码", "确认新密码"]) expect(context.dialog.queryByLabelText(label)).toBeNull();
  expect(context.dialogElement.querySelector("form")).toBeNull();
  return done;
}

async function expectClosedAndReopenEmpty(context: Context) {
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(document.activeElement).toBe(context.trigger);
  expect(screen.queryByText("密码已修改。")).toBeNull();
  await userEvent.click(context.trigger);
  const dialog = within(await screen.findByRole("dialog", { name: "修改密码" }));
  expect(document.activeElement).toBe(dialog.getByRole("heading", { level: 2, name: "修改密码" }));
  for (const label of ["当前密码", "新密码", "确认新密码"]) expect(dialog.getByLabelText<HTMLInputElement>(label).value).toBe("");
  expect(dialog.queryByRole("button", { name: "完成" })).toBeNull();
  expect(dialog.queryByText("密码已修改。")).toBeNull();
  expect(dialog.queryByRole("alert")).toBeNull();
}

describe("V1/V5：设置账号栏修改密码", () => {
  it("成功保留会话代次与缓存，只刷新被作废的密钥与令牌列表；焦点到结果态完成按钮，点击后关闭归还焦点，再打开空表单", async () => {
    const context = await openPasswordChange();
    const { runtime, api, session, channel, history } = context;
    const generation = runtime.session.currentGeneration();
    const sessionState = runtime.session.getSnapshot();
    // 外壳里读取失败的查询可能已经失效；改密码应保留原状态，而不是让所有查询变新鲜。
    const cache = runtime.queryClient.getQueryCache().getAll().map((query) => ({ query, data: query.state.data, isInvalidated: query.state.isInvalidated }));
    const reads = api.requests.filter((request) => request.method === "GET").map((request) => request.path);
    const invalidation = vi.spyOn(runtime.router, "invalidate");
    const invalidateQueries = vi.spyOn(runtime.queryClient, "invalidateQueries");
    const clear = vi.spyOn(runtime.queryClient, "clear");
    const broadcasts = channel.notifyChanged.mock.calls.length;
    await fill(context);
    await submit(context);
    const done = await expectPasswordChanged(context);

    expect(history.location.pathname).toBe("/settings/account");
    expect(screen.getByRole("heading", { level: 1, name: "账号" })).toBeTruthy();
    expect(runtime.session.currentGeneration()).toBe(generation);
    expect(runtime.session.getSnapshot()).toBe(sessionState);
    expect(session.current).toBe("listener");
    expect(session.accounts.listener?.password).toBe(newPassword);
    expect(api.requests.filter((request) => request.method === "GET").map((request) => request.path)).toEqual(reads);
    for (const { query, data, isInvalidated } of cache) {
      expect(runtime.queryClient.getQueryCache().get(query.queryHash)).toBe(query);
      expect(query.state.data).toBe(data);
      expect(query.state.isInvalidated, query.queryHash).toBe(isInvalidated);
    }
    expect(clear).not.toHaveBeenCalled();
    expect(invalidation).not.toHaveBeenCalled();
    // 改密作废了 Subsonic 密钥与管家令牌（D2）：只按这两个键刷新，其余缓存不动。
    const refreshed = [subsonicKeys.apiKeys(generation), stewardKeys.tokens(generation)];
    expect(invalidateQueries.mock.calls.map(([filters]) => filters)).toEqual(refreshed.map((queryKey) => ({ queryKey })));
    expect(channel.notifyChanged).toHaveBeenCalledTimes(broadcasts);
    expect(api.requestsTo("POST", passwordPath)).toHaveLength(1);
    const request = api.requestsTo("POST", passwordPath)[0];
    expect(request?.body).toEqual({ current_password: oldPassword, new_password: newPassword });
    expect(request?.headers.get("Idempotency-Key")).toBeNull();
    expect(request?.init.credentials).toBe("same-origin");
    expect(document.body.textContent).not.toContain(newPassword);
    await userEvent.click(done);
    await expectClosedAndReopenEmpty(context);
    expect(runtime.session.currentGeneration()).toBe(generation);
    expect(runtime.session.getSnapshot()).toBe(sessionState);
    for (const { query, data, isInvalidated } of cache) {
      expect(runtime.queryClient.getQueryCache().get(query.queryHash)).toBe(query);
      expect(query.state.data).toBe(data);
      expect(query.state.isInvalidated, query.queryHash).toBe(isInvalidated);
    }
    expect(clear).not.toHaveBeenCalled();
    expect(invalidation).not.toHaveBeenCalled();
    expect(invalidateQueries).toHaveBeenCalledTimes(refreshed.length);
    expect(channel.notifyChanged).toHaveBeenCalledTimes(broadcasts);
    expect(api.requestsTo("POST", passwordPath)).toHaveLength(1);
  });

  it("说明提示改密会作废 Subsonic 密钥与管家访问令牌", async () => {
    const context = await openPasswordChange();
    expect(context.dialog.getByText("修改后，其他设备需要重新登录；Subsonic 密钥和管家访问令牌都会失效，用到它们的客户端需要重新配置。")).toBeTruthy();
  });

  it("管理员没有当前密码字段，请求只带新密码并成功", async () => {
    const context = await openPasswordChange("curator");
    expect(context.dialog.queryByLabelText("当前密码")).toBeNull();
    await fill(context, null);
    await submit(context);
    await expectPasswordChanged(context);
    expect(context.api.requestsTo("POST", passwordPath)[0]?.body).toEqual({ new_password: newPassword });
  });

  it("403 当前密码错误关联字段、聚焦且保留输入，不退出登录；改对后可再次提交", async () => {
    const context = await openPasswordChange();
    const generation = context.runtime.session.currentGeneration();
    await fill(context, "wrong-password");
    await submit(context);
    await context.dialog.findByText("当前密码不正确。");
    expectFieldError(context, "当前密码", "当前密码不正确。");
    expect(context.dialog.getByLabelText<HTMLInputElement>("当前密码").value).toBe("wrong-password");
    expect(context.dialog.getByLabelText<HTMLInputElement>("新密码").value).toBe(newPassword);
    expect(context.dialog.getByLabelText<HTMLInputElement>("确认新密码").value).toBe(newPassword);
    expect(context.dialog.queryByRole("alert")).toBeNull();
    expect(context.history.location.pathname).toBe("/settings/account");
    expect(context.runtime.session.currentGeneration()).toBe(generation);
    expect(context.session.current).toBe("listener");
    expect(context.session.accounts.listener?.password).toBe(oldPassword);
    await userEvent.clear(context.dialog.getByLabelText("当前密码"));
    await userEvent.type(context.dialog.getByLabelText("当前密码"), oldPassword);
    expect(context.dialog.queryByText("当前密码不正确。")).toBeNull();
    await submit(context);
    await expectPasswordChanged(context);
    expect(context.runtime.session.currentGeneration()).toBe(generation);
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(2);
  });

  it("B5b：429 显示当前密码限速提示，保留会话、缓存和输入，仍可提交", async () => {
    const context = await openPasswordChange();
    const generation = context.runtime.session.currentGeneration();
    const state = context.runtime.session.getSnapshot();
    const cache = context.runtime.queryClient.getQueryCache().getAll().map((query) => ({ query, data: query.state.data }));
    const broadcasts = context.channel.notifyChanged.mock.calls.length;
    context.api.on("POST", passwordPath, () => sampleResponse("errors/too-many-attempts", { "Retry-After": "60" }));
    await fill(context);
    await submit(context);
    const alert = await context.dialog.findByRole("alert");
    expect(alert.textContent).toContain("当前密码错误次数过多，请几分钟后再试。");
    expect(context.dialog.queryByText("无法确认结果")).toBeNull();
    expect(context.dialog.getByLabelText("当前密码").getAttribute("aria-invalid")).not.toBe("true");
    expect(context.dialog.getByLabelText<HTMLInputElement>("当前密码").value).toBe(oldPassword);
    expect(context.dialog.getByLabelText<HTMLInputElement>("新密码").value).toBe(newPassword);
    expect(context.history.location.pathname).toBe("/settings/account");
    expect(context.runtime.session.getSnapshot()).toEqual(state);
    expect(context.runtime.session.currentGeneration()).toBe(generation);
    expect(context.channel.notifyChanged.mock.calls).toHaveLength(broadcasts);
    for (const item of cache) {
      expect(context.runtime.queryClient.getQueryCache().get(item.query.queryHash)).toBe(item.query);
      expect(item.query.state.data).toBe(item.data);
    }
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(1);
    expect(context.dialog.getByRole<HTMLButtonElement>("button", { name: "修改密码" }).disabled).toBe(false);
    await submit(context);
    await context.dialog.findByText("当前密码错误次数过多，请几分钟后再试。");
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(2);
    expect(context.runtime.session.currentGeneration()).toBe(generation);
  });

  it("400 invalid_input 只提示新密码规则，不显示账号规则或后端原文", async () => {
    const context = await openPasswordChange();
    context.api.on("POST", passwordPath, () => sampleResponse("errors/invalid-input-password"));
    await fill(context);
    await submit(context);
    await context.dialog.findByText(newPasswordRuleMessage());
    expectFieldError(context, "新密码", newPasswordRuleMessage());
    expect(context.dialog.queryByRole("alert")).toBeNull();
    expect(context.dialog.getByLabelText<HTMLInputElement>("当前密码").value).toBe(oldPassword);
    expect(context.dialog.queryByText(/用户名不能为空|新密码需要 6 到 72/)).toBeNull();
    expect(context.history.location.pathname).toBe("/settings/account");
  });

  it.each([
    ["网络失败", () => { throw new TypeError("响应中断"); }],
    ["503", () => sampleResponse("errors/database-unavailable")],
    ["无效成功响应", () => jsonResponse(200, { password_changed: false })],
  ])("%s 标为结果未确认，保留输入，不自动重试", async (_name, response) => {
    const context = await openPasswordChange();
    context.api.on("POST", passwordPath, response);
    await fill(context);
    await submit(context);
    const alert = await context.dialog.findByRole("alert");
    expect(within(alert).getByText("无法确认结果")).toBeTruthy();
    expect(context.dialog.getByLabelText<HTMLInputElement>("当前密码").value).toBe(oldPassword);
    expect(context.dialog.getByLabelText<HTMLInputElement>("新密码").value).toBe(newPassword);
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(1);
    expect(context.runtime.session.getSnapshot().status).toBe("authenticated");
    context.api.on("POST", passwordPath, () => sampleResponse("auth/password-changed"));
    await submit(context);
    await expectPasswordChanged(context);
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(2);
  });

  it("结果未确认提示退出后用新密码登录核对", async () => {
    const context = await openPasswordChange();
    context.api.on("POST", passwordPath, () => { throw new TypeError("响应中断"); });
    await fill(context);
    await submit(context);
    const alert = await context.dialog.findByRole("alert");
    expect(within(alert).getByText("无法确认结果")).toBeTruthy();
    expect(within(alert).getByText("无法确认密码是否已修改。请退出后使用新密码登录验证。")).toBeTruthy();
  });

  it("真正的 401 unauthorized 结束会话、清缓存并回到登录页", async () => {
    const context = await openPasswordChange();
    const generation = context.runtime.session.currentGeneration();
    context.api.on("POST", passwordPath, () => sampleResponse("errors/unauthorized"));
    await fill(context);
    await submit(context);
    await screen.findByRole("heading", { name: "登录" });
    expect(context.history.location.pathname).toBe("/login");
    expect(context.runtime.session.currentGeneration()).toBeGreaterThan(generation);
    expect(context.runtime.session.getSnapshot().status).toBe("anonymous");
    expect(context.runtime.queryClient.getQueryCache().getAll()).toHaveLength(0);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("提交中禁止取消与 Esc；成功后可用 Esc 关闭归还焦点，重新打开空表单", async () => {
    const context = await openPasswordChange();
    const gate = deferred<Response>();
    context.api.on("POST", passwordPath, () => gate.promise);
    await fill(context);
    await submit(context);
    expect(context.dialog.getByRole<HTMLButtonElement>("button", { name: "取消" }).disabled).toBe(true);
    expect(context.dialog.getByRole("button", { name: "正在修改…" }).getAttribute("aria-busy")).toBe("true");
    // jsdom 不把 Esc 转成原生 cancel；显式派发浏览器会发出的可取消事件。
    const cancel = new Event("cancel", { cancelable: true });
    fireEvent(context.dialogElement, cancel);
    await userEvent.keyboard("{Escape}");
    expect(cancel.defaultPrevented).toBe(true);
    expect(screen.getByRole("dialog", { name: "修改密码" })).toBe(context.dialogElement);
    const form = context.dialog.getByRole("button", { name: "正在修改…" }).closest("form");
    if (form === null) throw new Error("缺少改密码表单");
    fireEvent.submit(form);
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(1);
    await act(async () => { gate.resolve(sampleResponse("auth/password-changed")); });
    await expectPasswordChanged(context);
    const successCancel = new Event("cancel", { cancelable: true });
    fireEvent(context.dialogElement, successCancel);
    expect(successCancel.defaultPrevented).toBe(true);
    await expectClosedAndReopenEmpty(context);
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(1);
  });

  it("本地校验按当前密码、新密码、确认依次聚焦，失败不发请求", async () => {
    const context = await openPasswordChange();
    await submit(context);
    expectFieldError(context, "当前密码", "请输入当前密码。");
    for (const [value, message] of [["a".repeat(5), "密码至少需要 6 位。"], ["a".repeat(73), "密码最多 72 位。"], ["password1234密", "密码只能使用英文字母、数字和符号。"]] as const) {
      await fill(context, oldPassword, value);
      await submit(context);
      expectFieldError(context, "新密码", message);
    }
    await fill(context, oldPassword, newPassword, "different-password");
    await submit(context);
    expectFieldError(context, "确认新密码", "两次输入的密码不一致。");
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(0);
  });

  it("密码管理器字段指向当前账号，取消或 Esc 丢弃输入，再打开没有旧秘密", async () => {
    const context = await openPasswordChange();
    expect(document.activeElement).toBe(context.dialog.getByRole("heading", { level: 2, name: "修改密码" }));
    expect(context.dialog.getByLabelText("当前密码").getAttribute("autocomplete")).toBe("current-password");
    for (const label of ["新密码", "确认新密码"]) expect(context.dialog.getByLabelText(label).getAttribute("autocomplete")).toBe("new-password");
    const username = context.dialogElement.querySelector<HTMLInputElement>('input[autocomplete="username"]');
    expect(username?.value).toBe("listener");
    expect(username?.hidden).toBe(true);
    expect(username?.readOnly).toBe(true);
    await fill(context);
    fireEvent(context.dialogElement, new Event("cancel", { cancelable: true }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    await userEvent.click(screen.getByRole("button", { name: "修改密码" }));
    const dialog = within(await screen.findByRole("dialog"));
    for (const label of ["当前密码", "新密码", "确认新密码"]) expect(dialog.getByLabelText<HTMLInputElement>(label).value).toBe("");
    expect(context.api.requestsTo("POST", passwordPath)).toHaveLength(0);
  });
});
