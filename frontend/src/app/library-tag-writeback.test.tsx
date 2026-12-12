import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { decodeRootList, type RootListItemDTO } from "../features/library/api/decoders";
import { decodeTagLatest, decodeTagSummary } from "../features/tagwriteback/api/decoders";
import { sampleBody } from "../test/api-samples";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { installLibraryApi } from "../test/fake-library";
import { tagLatestPath, tagRunsPath, tagRunSample, tagSummaryPath } from "../test/fake-tag-writeback";
import { jsonResponse, sampleResponse } from "../test/http";
import { renderApp } from "../test/render-app";

function rootFromSample(status: RootListItemDTO["status"]) {
  const root = decodeRootList(sampleBody("library-roots/list")).items.find((item) => item.status === status);
  if (root === undefined) throw new Error(`目录列表样本缺少 ${status} 的目录`);
  return root;
}

const activeRoot = rootFromSample("active");
const disabledRoot = rootFromSample("disabled");
const allowedRoot = { ...activeRoot, tag_writeback_enabled: true };
const authorizationLabel = "允许写入文件标签";
const readOnlyLabel = "目录只读，不能写入文件标签";
const authorizationPath = `/api/v1/library-roots/${activeRoot.id}/tag-writeback`;
const authorizationQuestion = `允许写入“${activeRoot.name}”里的文件标签？`;
const writeLabel = "写入文件标签";

function setup(roots: RootListItemDTO[] = [activeRoot, disabledRoot]) {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installLibraryApi(api, { roots });
  api.on("GET", tagLatestPath, () => sampleResponse("tag-writeback/latest-empty"));
  renderApp({ path: "/settings/library" });
  return api;
}

async function rootRow(name: string) {
  const list = within(await screen.findByRole("list", { name: "音乐目录列表" }, { timeout: 8000 }));
  const row = list.getByText(name).closest("li");
  if (row === null) throw new Error(`没有找到目录 ${name} 所在的行`);
  return within(row);
}

async function processingRow() {
  const list = within(await screen.findByRole("list", { name: "全库处理" }));
  const row = list.getByText(writeLabel, { exact: true }).closest("li");
  if (row === null) throw new Error("没有找到写入文件标签的处理行");
  return within(row);
}

describe("目录行的标签写入授权", () => {
  it("开启先确认，保存后更新按下态和全库处理的可选范围", async () => {
    const api = setup();
    api.on("PUT", authorizationPath, () => jsonResponse(200, { enabled: true }));
    const user = userEvent.setup();
    const toggle = (await rootRow(activeRoot.name)).getByRole("button", { name: authorizationLabel, pressed: false });
    await user.click(toggle);

    const dialog = within(await screen.findByRole("dialog", { name: authorizationQuestion }));
    expect(dialog.getByText("写入前保存原标签，可以恢复。")).toBeTruthy();
    expect(api.requestsTo("PUT", authorizationPath)).toHaveLength(0);
    await user.click(dialog.getByRole("button", { name: "允许" }));

    const processing = await processingRow();
    expect(await processing.findByRole("option", { name: activeRoot.name })).toBeTruthy();
    expect(toggle.getAttribute("aria-pressed")).toBe("true");
    expect(screen.queryByRole("dialog", { name: authorizationQuestion })).toBeNull();
    expect(api.requestsTo("PUT", authorizationPath).map(({ body }) => body)).toEqual([{ enabled: true }]);
  });

  it("撤销无需确认，保存后取消按下态", async () => {
    const api = setup([allowedRoot]);
    api.on("PUT", authorizationPath, () => jsonResponse(200, { enabled: false }));
    const toggle = (await rootRow(activeRoot.name)).getByRole("button", { name: authorizationLabel, pressed: true });
    await userEvent.click(toggle);

    expect(await (await processingRow()).findByText("还没有允许写入的目录")).toBeTruthy();
    expect(toggle.getAttribute("aria-pressed")).toBe("false");
    expect(screen.queryByRole("dialog", { name: authorizationQuestion })).toBeNull();
    expect(api.requestsTo("PUT", authorizationPath).map(({ body }) => body)).toEqual([{ enabled: false }]);
  });

  it("只读目录显示带锁图标及读屏名，停用目录隐藏开关", async () => {
    const api = setup([{ ...activeRoot, writable: false }, disabledRoot]);
    const readOnly = await rootRow(activeRoot.name);
    const icon = readOnly.getByRole("img", { name: readOnlyLabel });
    expect(icon.querySelector("svg.lucide-lock")).not.toBeNull();
    expect(readOnly.queryByRole("button", { name: authorizationLabel })).toBeNull();
    await userEvent.click(icon);
    expect(screen.queryByRole("dialog", { name: authorizationQuestion })).toBeNull();
    expect(api.requestsTo("PUT", authorizationPath)).toHaveLength(0);

    const disabled = await rootRow(disabledRoot.name);
    expect(disabled.queryByRole("button", { name: authorizationLabel })).toBeNull();
    expect(disabled.queryByRole("img", { name: readOnlyLabel })).toBeNull();
  });

  it("开启时收到 409 root_unwritable，弹出失败提示并回到原值", async () => {
    const api = setup();
    const save = deferred<Response>();
    api.on("PUT", authorizationPath, () => save.promise);
    const user = userEvent.setup();
    const row = await rootRow(activeRoot.name);
    await user.click(row.getByRole("button", { name: authorizationLabel, pressed: false }));
    const dialog = within(await screen.findByRole("dialog", { name: authorizationQuestion }));
    await user.click(dialog.getByRole("button", { name: "允许" }));
    expect(await row.findByRole("button", { name: authorizationLabel, pressed: true })).toBeTruthy();

    save.resolve(jsonResponse(409, {
      error: { code: "root_unwritable", message: "无法写入音乐目录。" },
      request_id: "sample-request",
    }));
    const toast = within(await screen.findByRole("alert"));
    expect(toast.getByText("无法保存写入授权")).toBeTruthy();
    expect(toast.getByText("无法写入这个目录")).toBeTruthy();
    expect(row.getByRole("button", { name: authorizationLabel, pressed: false })).toBeTruthy();
    expect(api.requestsTo("PUT", authorizationPath).map(({ body }) => body)).toEqual([{ enabled: true }]);
  });
});

describe("全库处理的标签写入行", () => {
  it("没有允许写入的活动目录时提示原因，开始停用", async () => {
    const api = setup([activeRoot, { ...disabledRoot, tag_writeback_enabled: true }]);
    const row = await processingRow();
    expect(await row.findByText("还没有允许写入的目录")).toBeTruthy();
    const start = row.getByRole("button", { name: "开始整个曲库" });
    expect(start.getAttribute("aria-disabled")).toBe("true");
    await userEvent.click(start);
    expect(screen.queryByRole("dialog", { name: writeLabel })).toBeNull();
    expect(api.requestsTo("POST", tagSummaryPath)).toHaveLength(0);
  });

  it("撤销最后一个目录的授权后，保留上一批结果并在其后提示没有允许写入的目录", async () => {
    const api = setup([allowedRoot]);
    api.on("GET", tagLatestPath, () => sampleResponse("tag-writeback/latest-batch"));
    api.on("PUT", authorizationPath, () => jsonResponse(200, { enabled: false }));
    const user = userEvent.setup();
    const row = await processingRow();
    const resultText = /写入 1 个文件，跳过 11 个/;
    const noAuthorization = "还没有允许写入的目录";
    await row.findByText(resultText);
    expect(row.queryByText(noAuthorization)).toBeNull();

    const toggle = (await rootRow(activeRoot.name)).getByRole("button", { name: authorizationLabel, pressed: true });
    await user.click(toggle);

    const note = await row.findByText(noAuthorization);
    const result = row.getByText(resultText);
    expect(result.compareDocumentPosition(note) & Node.DOCUMENT_POSITION_FOLLOWING).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(row.getByRole("button", { name: "恢复这批" })).toBeTruthy();
    const start = row.getByRole("button", { name: "开始整个曲库" });
    expect(start.getAttribute("aria-disabled")).toBe("true");
    await user.click(start);
    expect(api.requestsTo("POST", tagSummaryPath)).toHaveLength(0);
  });

  it.each([
    { label: "整个曲库", scope: { type: "library" }, summary: "summary", description: "整个曲库" },
    { label: activeRoot.name, scope: { type: "root", root_id: activeRoot.id }, summary: "summary-root", description: `“${activeRoot.name}”目录` },
  ])("选择$label，确认汇总后按对应范围开始写入", async ({ label, scope, summary, description }) => {
    const notAllowed = { ...activeRoot, id: "00000000-0000-4000-8000-000000000003", name: "未授权目录" };
    const api = setup([allowedRoot, { ...disabledRoot, tag_writeback_enabled: true }, notAllowed]);
    const sample = decodeTagSummary(sampleBody(`tag-writeback/${summary}`));
    api.on("POST", tagSummaryPath, () => jsonResponse(200, {
      ...sample,
      releases: 3,
      files: 4,
      unchanged_files: 1,
      skipped: { cue_release: 2 },
    }));
    const run = { ...tagRunSample("start"), scope, total_files: 4 };
    let running = false;
    api.on("GET", tagLatestPath, () => jsonResponse(200, { current: running ? run : null, last_batch: null }));
    api.on("POST", tagRunsPath, () => {
      running = true;
      return jsonResponse(202, { run });
    });
    const user = userEvent.setup();
    const row = await processingRow();
    await row.findByRole("option", { name: activeRoot.name });
    const select = row.getByRole("combobox", { name: "写入范围" });
    expect(within(select).getAllByRole("option").map((option) => option.textContent)).toEqual(["整个曲库", activeRoot.name]);
    await user.selectOptions(select, label);
    await user.click(row.getByRole("button", { name: `开始${label}` }));

    const dialog = within(await screen.findByRole("dialog", { name: writeLabel }));
    expect(dialog.getByText(description)).toBeTruthy();
    for (const [unit, count] of [["张专辑", "3"], ["个文件要改", "1"], ["个已一致", "1"]] as const) {
      expect((await dialog.findByText(unit)).previousElementSibling?.textContent).toBe(count);
    }
    expect(dialog.getByRole("heading", { name: "要改的标签" })).toBeTruthy();
    expect(dialog.getByText("专辑名").nextElementSibling?.textContent).toBe("1 个文件");
    expect(dialog.getByText("标题").nextElementSibling?.textContent).toBe("1 个文件");
    expect(dialog.getByRole("heading", { name: "跳过" })).toBeTruthy();
    expect(dialog.getByText("CUE 分轨").nextElementSibling?.textContent).toBe("2 个文件");
    expect(api.requestsTo("POST", tagSummaryPath).map(({ body }) => body)).toEqual([{ scope }]);
    expect(api.requestsTo("POST", tagRunsPath)).toHaveLength(0);

    await user.click(dialog.getByRole("button", { name: "开始写入" }));
    expect(await row.findByRole("button", { name: "停止写入" })).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: writeLabel })).toBeNull();
    expect(api.requestsTo("POST", tagRunsPath).map(({ body }) => body)).toEqual([{ kind: "write", scope, request_key: expect.any(String) }]);
  });

  it("汇总没有改动时停用开始写入", async () => {
    const api = setup([allowedRoot]);
    const summary = decodeTagSummary(sampleBody("tag-writeback/summary"));
    api.on("POST", tagSummaryPath, () => jsonResponse(200, { ...summary, changed_files: 0, unchanged_files: 1, fields: {} }));
    const user = userEvent.setup();
    const row = await processingRow();
    await row.findByRole("option", { name: activeRoot.name });
    await user.click(row.getByRole("button", { name: "开始整个曲库" }));

    const dialog = within(await screen.findByRole("dialog", { name: writeLabel }));
    expect(await dialog.findByText("没有要改的标签")).toBeTruthy();
    const start = dialog.getByRole("button", { name: "开始写入" });
    expect(start).toHaveProperty("disabled", true);
    await user.click(start);
    expect(api.requestsTo("POST", tagRunsPath)).toHaveLength(0);
  });

  it("正在运行时显示进度和停止按钮，点击后取消该运行", async () => {
    const api = setup([allowedRoot]);
    const run = { ...tagRunSample("start"), processed_files: 2, changed_files: 2, total_files: 5 };
    const canceled = { ...run, state: "canceled", finished_at: tagRunSample("cancel").finished_at, restorable: true };
    let running = true;
    api.on("GET", tagLatestPath, () => jsonResponse(200, { current: running ? run : null, last_batch: running ? null : canceled }));
    const cancelPath = `${tagRunsPath}/${run.id}/cancel`;
    api.on("POST", cancelPath, () => {
      running = false;
      return jsonResponse(200, { run: canceled });
    });

    const row = await processingRow();
    const meter = await row.findByRole("progressbar", { name: "写入进度" });
    expect(meter.getAttribute("aria-valuenow")).toBe("2");
    expect(meter.getAttribute("aria-valuemax")).toBe("5");
    expect(meter.getAttribute("aria-valuetext")).toBe("2 / 5 个文件");
    expect(row.getByText("正在写入")).toBeTruthy();
    expect(row.getByText("2 / 5 个文件")).toBeTruthy();
    expect(row.queryByRole("button", { name: "开始整个曲库" })).toBeNull();

    await userEvent.click(row.getByRole("button", { name: "停止写入" }));
    expect(await row.findByText(/停止，已写入 2 个文件/)).toBeTruthy();
    expect(await row.findByRole("button", { name: "开始整个曲库" })).toBeTruthy();
    expect(row.queryByRole("progressbar", { name: "写入进度" })).toBeNull();
    expect(api.requestsTo("POST", cancelPath)).toHaveLength(1);
  });

  it("最近一批可恢复时先确认，再按运行编号恢复", async () => {
    const api = setup([allowedRoot]);
    const { last_batch: batch } = decodeTagLatest(sampleBody("tag-writeback/latest-batch"));
    if (batch === null) throw new Error("最近批次样本缺少写入批次");
    const scope = { type: "run", run_id: batch.id };
    const restore = { ...tagRunSample("restore"), id: "00000000-0000-4000-8000-000000000002", scope };
    let restoring = false;
    api.on("GET", tagLatestPath, () => jsonResponse(200, { current: restoring ? restore : null, last_batch: batch }));
    api.on("POST", tagRunsPath, () => {
      restoring = true;
      return jsonResponse(202, { run: restore });
    });
    const user = userEvent.setup();
    const row = await processingRow();
    expect(await row.findByText(/写入 1 个文件，跳过 11 个/)).toBeTruthy();
    await user.click(row.getByRole("button", { name: "恢复这批" }));

    const question = "恢复这批写入的原标签？";
    const dialog = within(await screen.findByRole("dialog", { name: question }));
    expect(dialog.getByText(/^1 个文件恢复成写入前的标签/)).toBeTruthy();
    expect(api.requestsTo("POST", tagRunsPath)).toHaveLength(0);
    await user.click(dialog.getByRole("button", { name: "恢复" }));

    expect(await row.findByRole("button", { name: "停止恢复" })).toBeTruthy();
    expect(screen.queryByRole("dialog", { name: question })).toBeNull();
    expect(api.requestsTo("POST", tagRunsPath).map(({ body }) => body)).toEqual([{ kind: "restore", scope, request_key: expect.any(String) }]);
  });
});
