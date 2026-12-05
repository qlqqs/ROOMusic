import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { decodeUpdateCheck } from "../features/system/api/decoders";
import { systemKeys } from "../features/system/query-keys";
import { sampleBody } from "../test/api-samples";
import { installFakeApi, installFakeSession, installOverviewApi } from "../test/fake-api";
import { installSystemApi } from "../test/fake-system";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";
import styles from "./shell/brand.module.css";

const updatePath = "/api/v1/admin/update-check";
const version = "0.8.13";
const plainName = `版本 ${version}，关于`;
const updateName = `版本 ${version}，有新版本 0.8.14，关于`;

function setup(current: "curator" | "listener", buildVersion: string | null = version, update: "no-update" | "status" | "error" = "no-update") {
  const api = installFakeApi();
  const session = installFakeSession(api, { current });
  installOverviewApi(api);
  installSystemApi(api, session, { version: { version: buildVersion, commit: null } });
  api.on("GET", updatePath, () => {
    if (update === "error") {
      return jsonResponse(500, { error: { code: "internal_error", message: "读取失败。" }, request_id: "sample-request" });
    }
    if (buildVersion === null) {
      return jsonResponse(200, { ...decodeUpdateCheck(sampleBody("update-check/no-update")), current_version: null });
    }
    return sampleResponse(`update-check/${update}`);
  });
  return { api, ...renderApp({ path: "/" }) };
}

describe("左上角版本标签", () => {
  it("管理员在品牌旁看到当前版本，点开进入“设置 › 关于”", async () => {
    const { history } = setup("curator");
    await screen.findByRole("heading", { level: 1, name: "概览" });
    const tag = (await screen.findAllByRole("link", { name: plainName }))[0];
    if (tag === undefined) throw new Error("没有版本标签");
    expect(tag.textContent).toBe(version);
    await userEvent.click(tag);
    expect(history.location.pathname).toBe("/settings/about");
  });

  it("开发构建没有版本号时显示 dev", async () => {
    setup("curator", null);
    const [tag] = await screen.findAllByRole("link", { name: "开发版本，关于" });
    expect(tag?.textContent).toBe("dev");
  });

  it("管理员有新版本时看到圆点，读屏名包含新版本号", async () => {
    setup("curator", version, "status");
    const tags = await screen.findAllByRole("link", { name: updateName });
    for (const tag of tags) {
      expect(tag.textContent).toBe(version);
      expect(tag.querySelector(`.${styles.updateDot}`)?.getAttribute("aria-hidden")).toBe("true");
    }
    expect(screen.queryAllByRole("link", { name: plainName })).toHaveLength(0);
  });

  it.each([
    ["无更新", "no-update", "success"],
    ["接口失败", "error", "error"],
  ] as const)("%s时无圆点，版本链接读屏名保持不变", async (_, response, queryStatus) => {
    const { api, runtime } = setup("curator", version, response);
    await screen.findByRole("heading", { level: 1, name: "概览" });
    const key = systemKeys.updateCheck(runtime.session.currentGeneration());
    await waitFor(() => expect(runtime.queryClient.getQueryState(key)?.status).toBe(queryStatus));
    expect(api.requestsTo("GET", updatePath)).toHaveLength(1);
    for (const tag of screen.getAllByRole("link", { name: plainName })) {
      expect(tag.querySelector(`.${styles.updateDot}`)).toBeNull();
    }
    expect(screen.queryAllByRole("link", { name: updateName })).toHaveLength(0);
  });

  it("成员看不到版本标签，也不请求版本或更新检查接口", async () => {
    const { api } = setup("listener");
    await screen.findByRole("heading", { level: 1, name: "概览" });
    for (const link of screen.getAllByRole("link", { name: "ROOMusic 概览" })) {
      const row = link.parentElement;
      if (row === null) throw new Error("品牌没有外层");
      expect(within(row).queryByRole("link", { name: /版本/ })).toBeNull();
    }
    expect(api.requestsTo("GET", "/api/v1/system/version")).toHaveLength(0);
    expect(api.requestsTo("GET", updatePath)).toHaveLength(0);
  });
});
