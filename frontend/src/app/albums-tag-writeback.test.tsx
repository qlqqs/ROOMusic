import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { albumGroup } from "../test/catalog-data";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { tagLatestPath, tagRunsPath, tagSummaryPath } from "../test/fake-tag-writeback";
import { sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const writeButton = "把列出的专辑写入文件标签";
const writeDialog = "写入文件标签";

function setup({ role = "admin", latest = "latest-empty", search = "" } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: role === "admin" ? "curator" : "listener" });
  installCatalogApi(api, { groups: [albumGroup(1, { title: "夜航", attention_count: 1 })] });
  api.on("GET", tagLatestPath, () => sampleResponse(`tag-writeback/${latest}`));
  api.on("POST", tagSummaryPath, () => sampleResponse("tag-writeback/summary-filter"));
  renderApp({ path: `/albums${search}` });
  return api;
}

async function toolbar() {
  return within(await screen.findByRole("search", { name: "筛选专辑" }));
}

describe("专辑列表的批量标签写入入口", () => {
  it("管理员的写入图标位于工具条末尾", async () => {
    setup();
    const filters = await toolbar();
    const write = filters.getByRole("button", { name: writeButton });
    expect(filters.getAllByRole("button").at(-1)).toBe(write);
    expect(write).toHaveProperty("disabled", false);
  });

  it("普通成员看不到写入图标，也不读取管理接口", async () => {
    const api = setup({ role: "user" });
    const filters = await toolbar();
    expect(await screen.findByRole("link", { name: /^夜航/ })).toBeTruthy();
    expect(filters.queryByRole("button", { name: writeButton })).toBeNull();
    expect(api.requestsTo("GET", tagLatestPath)).toHaveLength(0);
  });

  it("有正在运行的任务时停用写入图标", async () => {
    const api = setup({ latest: "latest-running" });
    const filters = await toolbar();
    const write = filters.getByRole("button", { name: writeButton });
    await waitFor(() => expect(write).toHaveProperty("disabled", true));
    await userEvent.click(write);
    expect(screen.queryByRole("dialog", { name: writeDialog })).toBeNull();
    expect(api.requestsTo("POST", tagSummaryPath)).toHaveLength(0);
  });

  it("按当前的筛选词与需要关注条件请求汇总", async () => {
    const api = setup({ search: `?q=${encodeURIComponent("夜航")}&attention=required&sort=added_at_desc` });
    const filters = await toolbar();
    expect(filters.getByRole("button", { name: "需要关注", pressed: true })).toBeTruthy();
    await userEvent.click(filters.getByRole("button", { name: writeButton }));

    const dialog = within(await screen.findByRole("dialog", { name: writeDialog }));
    expect(dialog.getByText("专辑列表 · 需要关注 · 筛选“夜航”")).toBeTruthy();
    expect(await dialog.findByRole("heading", { name: "要改的标签" })).toBeTruthy();
    expect(api.requestsTo("POST", tagSummaryPath).map(({ body }) => body)).toEqual([
      { scope: { type: "filter", q: "夜航", attention: "required" } },
    ]);
    expect(api.requestsTo("POST", tagRunsPath)).toHaveLength(0);
  });
});
