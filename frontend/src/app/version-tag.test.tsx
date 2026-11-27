import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installSystemApi } from "../test/fake-system";
import { renderApp } from "../test/render-app";

function setup(current: "curator" | "listener", version: string | null = "0.8.3") {
  const api = installFakeApi();
  const session = installFakeSession(api, { current });
  installOverviewApi(api);
  installSystemApi(api, session, { version: { version, commit: null } });
  return { api, ...renderApp({ path: "/" }) };
}

describe("左上角版本标签", () => {
  it("管理员在品牌旁看到当前版本，点开进入“设置 › 关于”", async () => {
    const { history } = setup("curator");
    await screen.findByRole("heading", { level: 1, name: "概览" });
    const tag = (await screen.findAllByRole("link", { name: "版本 0.8.3，关于" }))[0];
    if (tag === undefined) throw new Error("没有版本标签");
    expect(tag.textContent).toBe("v0.8.3");
    await userEvent.click(tag);
    expect(history.location.pathname).toBe("/settings/about");
  });

  it("开发构建没有版本号时显示 dev", async () => {
    setup("curator", null);
    const [tag] = await screen.findAllByRole("link", { name: "开发版本，关于" });
    expect(tag?.textContent).toBe("dev");
  });

  it("成员看不到版本标签，也不请求版本接口", async () => {
    const { api } = setup("listener");
    await screen.findByRole("heading", { level: 1, name: "概览" });
    for (const link of screen.getAllByRole("link", { name: "ROOMusic 概览" })) {
      const row = link.parentElement;
      if (row === null) throw new Error("品牌没有外层");
      expect(within(row).queryByRole("link", { name: /版本/ })).toBeNull();
    }
    expect(api.requestsTo("GET", "/api/v1/system/version")).toHaveLength(0);
  });
});
