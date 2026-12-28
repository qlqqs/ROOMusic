import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { decodeTagReleasePreview, decodeTagReleaseState } from "../features/tagwriteback/api/decoders";
import { chooseAlbumAction, openAlbumMenu } from "../test/album-actions";
import { sampleBody } from "../test/api-samples";
import { albumGroup } from "../test/catalog-data";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { installCatalogApi } from "../test/fake-catalog";
import { tagRunSample, tagRunsPath, tagWritebackPath } from "../test/fake-tag-writeback";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const changes = decodeTagReleasePreview(sampleBody("tag-writeback/preview-changes"));
const releaseId = changes.release_id;
const releasePath = `${tagWritebackPath}/releases/${releaseId}`;
const releaseScope = { type: "release", release_id: releaseId };
const writeLabel = "写入文件标签";
const restoreLabel = "恢复原标签";
const requestKey = expect.stringMatching(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i);

function setup({ state = "release-state", preview = "preview-changes" } = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  const group = albumGroup(1, { title: "夜航", track_count: 1, artwork: true });
  installCatalogApi(api, { groups: [{ ...group, representative: { ...group.representative, id: releaseId } }] });
  api.on("GET", `${releasePath}/state`, () => sampleResponse(`tag-writeback/${state}`));
  api.on("GET", releasePath, () => sampleResponse(`tag-writeback/${preview}`));
  renderApp({ path: `/albums/${group.id}` });
  return api;
}

async function openWriteDialog(user = userEvent.setup()) {
  await chooseAlbumAction(user, writeLabel);
  return within(await screen.findByRole("dialog", { name: writeLabel }));
}

const tick = (ms: number) => act(async () => {
  await vi.advanceTimersByTimeAsync(ms);
});

afterEach(() => {
  vi.useRealTimers();
});

describe("专辑详情的标签写入入口", () => {
  it.each([
    { state: "release-state", actions: [writeLabel] },
    { state: "release-state-written", actions: [writeLabel, restoreLabel] },
  ])("根据 $state 显示管理菜单项，无需读取文件预览", async ({ state, actions }) => {
    const api = setup({ state });
    const menu = await openAlbumMenu(userEvent.setup());
    const group = within(within(menu).getByRole("group", { name: "管理" }));
    for (const name of actions) expect(await group.findByRole("menuitem", { name })).toBeTruthy();
    expect(group.getAllByRole("menuitem", { name: /^(写入文件标签|恢复原标签)$/ }).map((item) => item.textContent)).toEqual(actions);
    expect(api.requestsTo("GET", `${releasePath}/state`)).toHaveLength(1);
    expect(api.requestsTo("GET", releasePath)).toHaveLength(0);
  });

  it("恢复确认显示可恢复文件数，确认后按发行编号恢复", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const api = setup({ state: "release-state-written" });
    const state = decodeTagReleaseState(sampleBody("tag-writeback/release-state-written"));
    api.on("GET", `${releasePath}/state`, () => jsonResponse(200, { ...state, restorable_files: 2 }));
    const restore = { ...tagRunSample("restore"), scope: releaseScope, total_files: 2 };
    api.on("POST", tagRunsPath, () => jsonResponse(202, { run: restore }));
    api.on("GET", `${tagRunsPath}/${restore.id}`, () => jsonResponse(200, { run: {
      ...restore,
      processed_files: 2,
      changed_files: 2,
      state: "succeeded",
      finished_at: "2026-01-01T00:00:01Z",
    } }));
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    await chooseAlbumAction(user, restoreLabel);

    const question = "恢复《夜航》的原标签？";
    const dialog = within(await screen.findByRole("dialog", { name: question }));
    expect(api.requestsTo("POST", tagRunsPath)).toHaveLength(0);
    expect(api.requestsTo("GET", releasePath)).toHaveLength(0);
    await user.click(dialog.getByRole("button", { name: "恢复 2 个文件" }));
    expect(await dialog.findByRole("button", { name: "正在恢复…" })).toBeTruthy();
    await tick(2000);

    expect(await screen.findByText("已恢复 2 个文件的原标签")).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: question })).toBeNull();
    expect(api.requestsTo("POST", tagRunsPath).map(({ body }) => body)).toEqual([
      { kind: "restore", scope: releaseScope, request_key: requestKey },
    ]);
  });
});

describe("专辑写入文件标签对话框", () => {
  it("展示整张专辑与单曲的改前改后值，以及待核实和已有歌词文件的标签", async () => {
    const api = setup();
    const preview = decodeTagReleasePreview(sampleBody("tag-writeback/preview-kept"));
    api.on("GET", releasePath, () => jsonResponse(200, {
      ...preview,
      files: preview.files.map((file) => ({ ...file, kept: [...file.kept, { field: "GENRE", reason: "unverified" }] })),
    }));
    const dialog = await openWriteDialog();

    const album = (await dialog.findByRole("heading", { name: "整张专辑" })).closest("section");
    const track = dialog.getByRole("heading", { name: "单曲" }).closest("section");
    const kept = dialog.getByRole("heading", { name: "保持原样" }).closest("section");
    if (album === null || track === null || kept === null) throw new Error("缺少写入预览的分组");
    for (const text of ["专辑名", "夜航", "夜航（现场）"]) expect(within(album).getByText(text)).toBeTruthy();
    for (const text of ["01", "标题", "Track 01", "灯塔"]) expect(within(track).getByText(text)).toBeTruthy();
    expect(within(kept).getAllByRole("listitem").map((item) => item.textContent)).toEqual([
      "流派待核实",
      "歌词1 首旁边已有歌词文件",
    ]);
    expect(dialog.getByRole("button", { name: "写入 1 个文件" })).toHaveProperty("disabled", false);
    expect(api.requestsTo("POST", tagRunsPath)).toHaveLength(0);
  });

  it("改后的封面取专辑封面的小缩略图", async () => {
    const api = setup();
    api.on("GET", releasePath, () => jsonResponse(200, {
      ...changes,
      files: changes.files.map((file) => ({ ...file, album_changes: [{ field: "ARTWORK", before: [], after: ["image/png"] }] })),
    }));
    const dialog = await openWriteDialog();
    expect((await dialog.findByRole("img", { name: "新封面" })).getAttribute("src")).toBe("/api/v1/artworks/cover-001.png?size=128");
  });

  it.each([
    { preview: "preview-unchanged", message: "文件标签和资料库一致", settings: false },
    { preview: "preview-denied", message: "“华语”目录没有允许写入", settings: true },
    { preview: "preview-cue", message: "CUE 分轨的专辑不写入文件标签", settings: false },
  ])("$message，仅显示现状且没有写入按钮", async ({ preview, message, settings }) => {
    const api = setup({ preview });
    const user = userEvent.setup();
    const dialog = await openWriteDialog(user);

    expect(await dialog.findByText(message)).toBeTruthy();
    expect(dialog.getAllByRole("heading").map((heading) => heading.textContent)).toEqual([writeLabel]);
    expect(dialog.getAllByRole("button").map((button) => button.getAttribute("aria-label") ?? button.textContent)).toEqual(["关闭", "关闭"]);
    if (settings) {
      expect(dialog.getByRole("link", { name: "去设置" }).getAttribute("href")).toBe("/settings/library");
    } else {
      expect(dialog.queryByRole("link")).toBeNull();
    }
    const [close] = dialog.getAllByRole("button", { name: "关闭" });
    if (close === undefined) throw new Error("缺少关闭按钮");
    await user.click(close);
    expect(screen.queryByRole("dialog", { name: writeLabel })).toBeNull();
    expect(api.requestsTo("POST", tagRunsPath)).toHaveLength(0);
  });

  it("写入后轮询扫描等待及结束状态，结果提示可按运行编号恢复", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const api = setup();
    const start = { ...tagRunSample("start"), scope: releaseScope };
    const restore = { ...tagRunSample("restore"), id: "00000000-0000-4000-8000-000000000002" };
    const restoreScope = { type: "run", run_id: start.id };
    let restoring = false;
    api.on("POST", tagRunsPath, () => jsonResponse(202, { run: restoring ? { ...restore, scope: restoreScope } : start }));

    const runPath = `${tagRunsPath}/${start.id}`;
    let scanned = false;
    api.on("GET", runPath, () => {
      if (!scanned) return jsonResponse(200, { run: { ...tagRunSample("waiting"), scope: releaseScope } });
      return jsonResponse(200, { run: {
        ...start,
        state: "succeeded",
        processed_files: 1,
        changed_files: 1,
        restorable: true,
        finished_at: "2026-01-01T00:00:01Z",
      } });
    });
    api.on("GET", `${tagRunsPath}/${restore.id}`, () => jsonResponse(200, { run: {
      ...restore,
      scope: restoreScope,
      state: "succeeded",
      processed_files: 1,
      changed_files: 1,
      finished_at: "2026-01-01T00:00:01Z",
    } }));
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const dialog = await openWriteDialog(user);
    await user.click(await dialog.findByRole("button", { name: "写入 1 个文件" }));
    expect((await dialog.findByRole("button", { name: "正在写入…" })).getAttribute("aria-busy")).toBe("true");
    expect(api.requestsTo("POST", tagRunsPath).map(({ body }) => body)).toEqual([
      { kind: "write", scope: releaseScope, request_key: requestKey },
    ]);
    expect(api.requestsTo("GET", runPath)).toHaveLength(0);

    await tick(2000);
    expect(await dialog.findByText("等扫描结束")).toBeTruthy();
    expect(api.requestsTo("GET", runPath)).toHaveLength(1);
    scanned = true;
    await tick(2000);

    const result = await screen.findByText("已写入 1 个文件");
    const toast = result.closest<HTMLElement>('[role="status"]');
    if (toast === null) throw new Error("没有找到写入结果提示");
    expect(screen.queryByRole("dialog", { name: writeLabel })).toBeNull();
    expect(api.requestsTo("GET", runPath)).toHaveLength(2);
    restoring = true;
    await user.click(within(toast).getByRole("button", { name: "恢复" }));
    await tick(2000);

    expect(await screen.findByText("已恢复 1 个文件的原标签")).toBeTruthy();
    expect(api.requestsTo("POST", tagRunsPath).map(({ body }) => body)).toEqual([
      { kind: "write", scope: releaseScope, request_key: requestKey },
      { kind: "restore", scope: restoreScope, request_key: requestKey },
    ]);
  });

  it("收到 409 tag_writeback_running 时在对话框内显示说明", async () => {
    const api = setup();
    api.on("POST", tagRunsPath, () => sampleResponse("tag-writeback/already-running"));
    const user = userEvent.setup();
    const dialog = await openWriteDialog(user);
    await user.click(await dialog.findByRole("button", { name: "写入 1 个文件" }));

    const error = within(await dialog.findByRole("alert"));
    expect(error.getByText("无法开始写入")).toBeTruthy();
    expect(error.getByText("已有一批正在写入或恢复，结束后再试")).toBeTruthy();
    expect(dialog.getByRole("button", { name: "写入 1 个文件" })).toHaveProperty("disabled", false);
    expect(api.requestsTo("POST", tagRunsPath)).toHaveLength(1);
  });

  it("从写入成功提示发起恢复，收到 409 tag_writeback_running 时弹出失败提示", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const api = setup();
    const run = { ...tagRunSample("start"), scope: releaseScope };
    api.on("POST", tagRunsPath, () => jsonResponse(202, { run }));
    api.on("GET", `${tagRunsPath}/${run.id}`, () => jsonResponse(200, { run: {
      ...run,
      state: "succeeded",
      processed_files: 1,
      changed_files: 1,
      restorable: true,
      finished_at: "2026-01-01T00:00:01Z",
    } }));
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    const dialog = await openWriteDialog(user);
    await user.click(await dialog.findByRole("button", { name: "写入 1 个文件" }));
    await dialog.findByRole("button", { name: "正在写入…" });
    await tick(2000);

    const notifications = within(await screen.findByRole("region", { name: "提示" }));
    expect(await notifications.findByText("已写入 1 个文件")).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: writeLabel })).toBeNull();
    api.on("POST", tagRunsPath, () => sampleResponse("tag-writeback/already-running"));
    await user.click(notifications.getByRole("button", { name: "恢复" }));

    const alert = within(await waitFor(() => within(screen.getByRole("region", { name: "提示" })).getByRole("alert")));
    expect(alert.getByText("无法开始恢复")).toBeTruthy();
    expect(alert.getByText("已有一批正在写入或恢复，结束后再试")).toBeTruthy();
    expect(api.requestsTo("POST", tagRunsPath).map(({ body }) => body)).toEqual([
      { kind: "write", scope: releaseScope, request_key: requestKey },
      { kind: "restore", scope: { type: "run", run_id: run.id }, request_key: requestKey },
    ]);
  });
});
