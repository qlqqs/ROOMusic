import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { RecommendationSettingsDTO } from "../features/recommendations/api/decoders";
import { decode as d } from "../shared/api";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { jsonResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const path = "/settings/recommendations";
const apiPath = "/api/v1/admin/recommendations/settings";
const defaults: RecommendationSettingsDTO = {
  daily_mix_enabled: false,
  sonic_available: true,
  generated_today: 0,
  timezone: "Asia/Shanghai",
};
const decodeToggle = d.defineDecoder(d.object({ daily_mix_enabled: d.boolean() }));

function setup({ current = "curator", overrides = {} }: { current?: "curator" | "listener"; overrides?: Partial<RecommendationSettingsDTO> } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current });
  let settings = { ...defaults, ...overrides };
  api.on("GET", apiPath, () => jsonResponse(200, settings));
  api.on("PUT", apiPath, ({ body }) => {
    const request = decodeToggle(body);
    settings = { ...settings, ...request, generated_today: request.daily_mix_enabled ? 3 : 0 };
    return jsonResponse(200, settings);
  });
  return api;
}

const dailyMixSwitch = () => screen.findByRole<HTMLInputElement>("switch", { name: "每日推荐" });

describe("设置 › 推荐", () => {
  it("管理员的设置导航显示推荐入口，打开后能读到开关", async () => {
    const api = setup();
    renderApp({ path: "/settings/account" });
    const settings = within(await screen.findByRole("navigation", { name: "设置" }));
    const link = settings.getByRole("link", { name: "推荐" });
    expect(link.getAttribute("href")).toBe(path);
    await userEvent.click(link);
    expect(await screen.findByRole("heading", { level: 1, name: "推荐" })).toBeTruthy();
    expect((await dailyMixSwitch()).checked).toBe(false);
    expect(api.requestsTo("GET", apiPath)).toHaveLength(1);
  });

  it("成员没有推荐入口，直接访问时提示权限且不发出管理请求", async () => {
    const api = setup({ current: "listener" });
    renderApp({ path });
    expect(await screen.findByRole("heading", { name: "需要管理员权限" })).toBeTruthy();
    const settings = within(screen.getByRole("navigation", { name: "设置" }));
    expect(settings.queryByRole("link", { name: "推荐" })).toBeNull();
    expect(screen.queryByRole("switch", { name: "每日推荐" })).toBeNull();
    expect(api.requestsTo("GET", apiPath)).toHaveLength(0);
    expect(api.requestsTo("PUT", apiPath)).toHaveLength(0);
  });

  it("开启与关闭各提交布尔值，开启后显示今日生成账号数和时区", async () => {
    const api = setup();
    renderApp({ path });
    const toggle = await dailyMixSwitch();
    expect(toggle.checked).toBe(false);
    expect(screen.queryByText("今天已生成")).toBeNull();
    expect(screen.queryByText("更新时间")).toBeNull();

    await userEvent.click(toggle);
    expect(await screen.findByText("3 个账号")).toBeTruthy();
    expect(screen.getByText("今天已生成")).toBeTruthy();
    expect(screen.getByText("更新时间")).toBeTruthy();
    expect(screen.getByText("每天 0 点（Asia/Shanghai）")).toBeTruthy();
    expect(toggle.checked).toBe(true);
    expect(toggle.disabled).toBe(false);

    await userEvent.click(toggle);
    await waitFor(() => {
      expect(toggle.checked).toBe(false);
      expect(toggle.disabled).toBe(false);
      expect(screen.queryByText("今天已生成")).toBeNull();
      expect(screen.queryByText("更新时间")).toBeNull();
    });
    expect(api.requestsTo("PUT", apiPath).map(({ body }) => body)).toEqual([{ daily_mix_enabled: true }, { daily_mix_enabled: false }]);
  });

  it("声音分析不可用时停用开关并用原因替代常规说明", async () => {
    const api = setup({ overrides: { daily_mix_enabled: true, sonic_available: false, generated_today: 3 } });
    renderApp({ path });
    const toggle = await dailyMixSwitch();
    expect(toggle.disabled).toBe(true);
    expect(toggle.checked).toBe(false);
    const description = document.getElementById(toggle.getAttribute("aria-describedby") ?? "");
    expect(description?.textContent).toBe("需要先开启声音分析。当前实例设置了 ROOMUSIC_SONIC_ANALYSIS=off。");
    expect(screen.queryByText(/对所有账号生效/)).toBeNull();
    expect(screen.queryByText("今天已生成")).toBeNull();
    await userEvent.click(toggle);
    expect(api.requestsTo("PUT", apiPath)).toHaveLength(0);
  });

  it("切换失败时弹出错误并恢复服务器原来的设置", async () => {
    const api = setup();
    api.on("PUT", apiPath, () => jsonResponse(500, { error: { code: "internal_error", message: "保存失败" }, request_id: "recommendation-settings-failed" }));
    renderApp({ path });
    const toggle = await dailyMixSwitch();
    await userEvent.click(toggle);
    const alert = within(await screen.findByRole("alert"));
    expect(alert.getByText("无法更改每日推荐")).toBeTruthy();
    expect(toggle.checked).toBe(false);
    expect(toggle.disabled).toBe(false);
    expect(screen.queryByText("今天已生成")).toBeNull();
    expect(api.requestsTo("PUT", apiPath).map(({ body }) => body)).toEqual([{ daily_mix_enabled: true }]);
  });
});
