import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { decodeRedoRun, type CurationModelProgressDTO } from "../features/curation/api/decoders";
import { formatDateTime } from "../shared/lib/time";
import { sampleBody } from "../test/api-samples";
import { enableCuration, respondToRedoPreview } from "../test/curation-data";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { installCurationApi } from "../test/fake-curation";
import { installLibraryApi } from "../test/fake-library";
import { jsonResponse } from "../test/http";
import { processStart } from "../test/process-action";
import { renderApp } from "../test/render-app";

const base = "/api/v1/admin/curation";
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;
const redoCommands = [
  ["全部重新修正", "corrections/redo"],
  ["全部重新查询", "requery"],
  ["全部重新判断", "judgements/redo"],
] as const;

function setup() {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installLibraryApi(api);
  const curation = installCurationApi(api);
  enableCuration(curation);
  curation.redo.corrections = { scopes: 7 };
  curation.redo.query = { unsettled: 3, all: 11, excluded: 4, available: true, reason: null };
  curation.redo.judgement = { unsettled: 2, all: 9, untraceable: 5 };
  curation.redo.rejudged = 7;
  return { api, curation };
}

const processing = async () => within(await screen.findByRole("list", { name: "全库处理" }, { timeout: 8000 }));

async function openDialog(user: ReturnType<typeof userEvent.setup>, label: string, title = `${label}？`) {
  const table = await processing();
  await user.click(await processStart(table, label));
  return within(await screen.findByRole("dialog", { name: title }));
}

/** 样本是全新重做（六步，停在备份）；保留已定的从扫描开始，只有四步。 */
function freshRun() {
  return decodeRedoRun(sampleBody("curation/redo-run-start")).run;
}

function scanRun() {
  const run = freshRun();
  return {
    ...run,
    mode: "keep_settled" as const,
    stage: "scan" as const,
    reset: null,
    stages: run.stages.filter((stage) => stage.name !== "backup" && stage.name !== "reset").map((stage, index) => ({ ...stage, state: index === 0 ? ("running" as const) : ("pending" as const) })),
  };
}

function steps(dialog: ReturnType<typeof within>) {
  return within(dialog.getByRole("list", { name: "依次执行" })).getAllByRole("listitem").map((step) =>
    within(step).getAllByText(/\S/).map((part) => part.textContent),
  );
}

describe("全库处理：单独重做各环节", () => {
  it("全部重新修正等读到目录数才可确认，提交带幂等键并更新待重做数", async () => {
    const { api, curation } = setup();
    const preview = deferred<void>();
    api.on("GET", `${base}/redo/preview`, async () => {
      await preview.promise;
      const { status, body } = respondToRedoPreview(curation);
      return jsonResponse(status, body);
    });
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "全部重新修正");
    const confirm = dialog.getByRole<HTMLButtonElement>("button", { name: "全部重新修正" });
    expect(dialog.getByText("正在统计…")).toBeTruthy();
    expect(confirm.disabled).toBe(true);
    await user.click(confirm);
    expect(api.requestsTo("POST", `${base}/corrections/redo`)).toHaveLength(0);

    preview.resolve();
    expect((await dialog.findByText("交给模型重新修正，排在日常整理之后。")).closest("p")?.textContent).toBe("7 个目录交给模型重新修正，排在日常整理之后。");
    expect(confirm.disabled).toBe(false);
    await user.click(confirm);
    const table = await processing();
    expect(await screen.findByText("已将 7 个目录加入队列，模型稍后将重新修正")).toBeTruthy();
    expect(await table.findByText("待重新修正 7 个")).toBeTruthy();
    const requests = api.requestsTo("POST", `${base}/corrections/redo`);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toBeUndefined();
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(uuid);
  });

  it("确认修正前别处开始全库重扫，409 说明等做完或停止后再用", async () => {
    const { api, curation } = setup();
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "全部重新修正");
    await dialog.findByText("交给模型重新修正，排在日常整理之后。");
    curation.redo.run = scanRun();
    await user.click(dialog.getByRole("button", { name: "全部重新修正" }));

    expect(await dialog.findByText("正在全库重扫，完成或停止后才能使用。")).toBeTruthy();
    expect(api.requestsTo("POST", `${base}/corrections/redo`)).toHaveLength(1);
    expect((await processing()).queryByText(/^已将 7 个目录/)).toBeNull();
  });

  it("先重新修正搁置的目录再全部重新修正，顶部只留最新提交的结果", async () => {
    const { curation } = setup();
    curation.corrections.progress.shelved = 2;
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const table = await processing();
    const again = await processStart(table, "重新修正");
    await user.click(again);
    const retryNotice = "已重新加入待修正队列，模型稍后将重新修正这些目录。";
    const redoNotice = "已将 7 个目录加入队列，模型稍后将重新修正";
    expect(await screen.findByText(retryNotice)).toBeTruthy();
    await waitFor(() => expect(again.getAttribute("aria-disabled")).toBe("true"));

    // 全部重做后刷新时，后台又有目录搁置，可以再次只处理搁置项。
    curation.corrections.progress.shelved = 1;
    const dialog = await openDialog(user, "全部重新修正");
    await dialog.findByText("交给模型重新修正，排在日常整理之后。");
    await user.click(dialog.getByRole("button", { name: "全部重新修正" }));
    expect(await screen.findByText(redoNotice)).toBeTruthy();
    expect(screen.queryByText(retryNotice)).toBeNull();

    await table.findByText("搁置 1 个目录 · 待重新修正 7 个");
    // 下拉保持上次的选择（全部重新修正），切回“重新修正”再开始。
    await user.click(await processStart(table, "重新修正"));
    expect(await screen.findByText(retryNotice)).toBeTruthy();
    expect(screen.queryByText(redoNotice)).toBeNull();
  });

  it("全部重新查询说明重查与保留的张数、播报警示，确认后按 all 提交", async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "全部重新查询");
    expect((await dialog.findByText(/^重新向外部来源查询/)).closest("p")?.textContent).toMatch(/^11 张专辑重新向外部来源查询/);
    expect(dialog.getByText(/人工选定或驳回的、管家写入的以及通过模型找到的 4 张专辑保持不变/)).toBeTruthy();
    const warning = dialog.getByRole("status");
    expect(warning.getAttribute("data-tone")).toBe("warning");
    expect(warning.textContent).toMatch(/已确定的匹配也会重新查询，可能更换为其他发行.*耗时较长/);
    await user.click(dialog.getByRole("button", { name: "全部重新查询" }));

    expect(await screen.findByText("已将 11 张专辑加入队列，结果将由后台写入")).toBeTruthy();
    const requests = api.requestsTo("POST", `${base}/requery`);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toEqual({ scope: "all" });
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(uuid);
  });

  it("外部查询不可用时显示理由，计数非零也不能确认", async () => {
    const { api, curation } = setup();
    curation.redo.query = { ...curation.redo.query, available: false, reason: "MusicBrainz 已停用" };
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "全部重新查询");
    expect(await dialog.findByText("MusicBrainz 已停用。")).toBeTruthy();
    const confirm = dialog.getByRole<HTMLButtonElement>("button", { name: "全部重新查询" });
    expect(confirm.disabled).toBe(true);
    await user.click(confirm);
    expect(api.requestsTo("POST", `${base}/requery`)).toHaveLength(0);
  });

  it.each([{ mode: "unsettled", count: 2 }, { mode: "all", count: 9 }] as const)("全部重新判断确认 $mode 时提交所选范围", async ({ mode, count }) => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "全部重新判断");
    const choices = within(await dialog.findByRole("group", { name: "重新判断的方式" }));
    const unsettled = choices.getByRole("radio", { name: /^只重新判断无结论的项\s*2 项/ });
    const all = choices.getByRole("radio", { name: /^全部重新判断，结论变化时才替换\s*9 项/ });
    expect(unsettled).toHaveProperty("checked", true);
    expect(all).toHaveProperty("checked", false);
    expect(dialog.queryByText(/找不到当初执行的操作/)).toBeNull();
    expect(dialog.queryByText(/结论变化时，会先撤销/)).toBeNull();
    if (mode === "all") {
      await user.click(all);
      expect(all).toHaveProperty("checked", true);
      expect(dialog.getByText("5 项找不到当初执行的操作，不重判。")).toBeTruthy();
      const warning = dialog.getByRole("status");
      expect(warning.getAttribute("data-tone")).toBe("warning");
      expect(warning.textContent).toMatch(/结论变化时，会先撤销.*之后人工修改的内容也会被覆盖/);
    }
    await user.click(dialog.getByRole("button", { name: "重新判断" }));

    expect(await screen.findByText(`已将 ${count} 项重新加入队列，模型稍后将重新判断`)).toBeTruthy();
    const requests = api.requestsTo("POST", `${base}/judgements/redo`);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toEqual({ mode });
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(uuid);
  });

  it.each([
    { unavailable: "not_configured", kind: null, reason: "尚未配置整理模型" },
    { unavailable: "configuration", kind: "configuration", reason: "模型层已暂停" },
    { unavailable: "empty_replies", kind: "empty_replies", reason: "模型层已暂停" },
  ] as const)("$unavailable 时模型按钮停用，悬停写理由，外部查询仍可用", async ({ unavailable, kind, reason }) => {
    const { api, curation } = setup();
    curation.model.state = "unavailable";
    curation.model.unavailableReason = unavailable;
    if (kind !== null) curation.model.pause = { kind, detail: null, retryAt: null };
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const table = await processing();
    for (const [label, path] of [redoCommands[0], redoCommands[2]]) {
      await processStart(table, label);
      const button = table.getByRole("button", { name: `开始${label}`, description: reason });
      expect(button.getAttribute("aria-disabled")).toBe("true");
      await user.hover(button);
      expect(await screen.findByText(reason, { selector: 'div[aria-hidden="true"]', exact: true })).toBeTruthy();
      await user.click(button);
      expect(api.requestsTo("POST", `${base}/${path}`)).toHaveLength(0);
    }
    expect((await processStart(table, "全部重新查询")).getAttribute("aria-disabled")).toBeNull();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.requestsTo("GET", `${base}/redo/preview`)).toHaveLength(0);
  });

  it.each([
    ["limit_reached", "daily_limit", null],
    ["unavailable", "temporary", "provider_error"],
  ] satisfies [CurationModelProgressDTO["state"], NonNullable<CurationModelProgressDTO["pause_kind"]>, CurationModelProgressDTO["unavailable_reason"]][])(
    "%s（%s）时仍可把模型工作排队",
    async (state, kind, unavailable) => {
      const { curation } = setup();
      curation.model.state = state;
      curation.model.pause = { kind, detail: null, retryAt: null };
      curation.model.unavailableReason = unavailable;
      renderApp({ path: "/settings/library" });

      const table = await processing();
      for (const [label] of [redoCommands[0], redoCommands[2]]) {
        const button = (await processStart(table, label)) as HTMLButtonElement;
        expect(button.disabled).toBe(false);
        expect(button.getAttribute("aria-disabled")).toBeNull();
      }
    },
  );
});

describe("全库处理：全库重扫", () => {
  it("保留已确定的结果：按顺序确认四步并发送对应方式", async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "保留已确定的结果", "全库重扫：保留已确定的结果？");
    await dialog.findByRole("list", { name: "依次执行" });
    expect(steps(dialog)).toEqual([
      ["程序扫描", "重新读取每个文件"],
      ["模型修正", "7 个目录"],
      ["外部查询", "未确定的 3 张"],
      ["模型判断", "无结论的 2 项"],
    ]);
    expect(dialog.getByText("上一步完成后才开始下一步；扫描失败或停止时，后续步骤不再执行。")).toBeTruthy();
    expect(dialog.queryByRole("status")).toBeNull();
    await user.click(dialog.getByRole("button", { name: "开始重扫" }));

    expect(await (await processing()).findByText("第 1/4 步 程序扫描")).toBeTruthy();
    const requests = api.requestsTo("POST", `${base}/redo-runs`);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toEqual({ mode: "keep_settled" });
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(uuid);
  });

  it("撤销全部整理：先备份、撤销，再跑四步，警告只能从备份恢复", async () => {
    const { api, curation } = setup();
    curation.redo.reset = { operations: 1234 };
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "撤销全部整理，从头重做", "全库重扫：撤销全部整理，从头重做？");
    await dialog.findByRole("list", { name: "依次执行" });
    expect(steps(dialog)).toEqual([
      ["备份", "备份整个曲库，作为恢复用的退路"],
      ["撤销整理结果", "撤销 1,234 项整理操作"],
      ["程序扫描", "重新读取每个文件"],
      ["模型修正", "全部目录"],
      ["外部查询", "全部专辑从头匹配"],
      ["模型判断", "重做后新产生的待定项"],
    ]);
    expect(dialog.getByText("上一步完成后才开始下一步；备份失败时不会撤销任何内容。")).toBeTruthy();
    const warning = dialog.getByRole("status");
    expect(warning.getAttribute("data-tone")).toBe("warning");
    expect(warning.textContent).toMatch(/撤销全部整理结果，包括你手动修改的字段.*只能从备份恢复/);
    await user.click(dialog.getByRole("button", { name: "开始重扫" }));

    expect(await (await processing()).findByText("第 1/6 步 备份")).toBeTruthy();
    const requests = api.requestsTo("POST", `${base}/redo-runs`);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toEqual({ mode: "redo_settled" });
  });

  it("备份不可用时不能开始全新重做，并写明原因", async () => {
    const { api, curation } = setup();
    curation.redo.backup = { available: false, reason: "备份目录不存在" };
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "撤销全部整理，从头重做", "全库重扫：撤销全部整理，从头重做？");
    await dialog.findByRole("list", { name: "依次执行" });
    expect(dialog.getByRole("status").textContent).toBe("无法备份：备份目录不存在。备份可用后才能开始。");
    const confirm = dialog.getByRole<HTMLButtonElement>("button", { name: "开始重扫" });
    expect(confirm.disabled || confirm.getAttribute("aria-disabled") === "true").toBe(true);
    await user.click(confirm);
    expect(api.requestsTo("POST", `${base}/redo-runs`)).toHaveLength(0);
  });

  it("全新重做在撤销时，表里写第几步与剩余数，流程条的扫描一步同步进度", async () => {
    const { curation } = setup();
    const run = freshRun();
    curation.redo.run = {
      ...run,
      stage: "reset",
      stage_index: 1,
      stages: [{ name: "backup", state: "done", remaining: null }, { name: "reset", state: "running", remaining: 120 }, ...run.stages.slice(2)],
    };
    renderApp({ path: "/settings/library" });
    const table = await processing();
    expect(await table.findByText("第 2/6 步 撤销整理结果（剩余 120 项）")).toBeTruthy();
    const flow = within(screen.getByRole("list", { name: "曲库的处理流程" }));
    expect(flow.getByRole("link", { name: /^扫描：/ }).getAttribute("aria-label")).toBe("扫描：全库重扫 2/6 · 撤销整理结果 · 剩余 120 项");
    expect(flow.getByRole("link", { name: /^识别：/ }).getAttribute("aria-label")).not.toMatch(/全库重扫/);
  });

  it("全新重做完成且有没能撤销的操作时，现状写出条数", async () => {
    const { curation } = setup();
    const finishedAt = "2026-01-01T00:03:00Z";
    const run = freshRun();
    curation.redo.run = {
      ...run,
      state: "succeeded",
      stage: "done",
      stage_index: 6,
      finished_at: finishedAt,
      stages: run.stages.map((stage) => ({ ...stage, state: "done" as const })),
      reset: { reverted: 40, failed: [{ type: "artist_split", code: "not_revertible", count: 2 }, { type: "release_merge", code: "revert_conflict", count: 1 }] },
    };
    renderApp({ path: "/settings/library" });
    const table = await processing();
    expect(await table.findByText(`${formatDateTime(finishedAt)} 完成 · 3 项未能撤销，已直接清除`)).toBeTruthy();
  });

  it.each([
    { blockedBy: "没配模型", reason: "还没配置整理模型" },
    { blockedBy: "自动整理暂停", reason: "自动整理已暂停" },
  ])("$blockedBy 时确认框只跳过两个模型步骤，写明服务端原因", async ({ blockedBy, reason }) => {
    const { curation } = setup();
    if (blockedBy === "没配模型") {
      curation.model.state = "unavailable";
      curation.model.unavailableReason = "not_configured";
    } else {
      curation.settings.paused = true;
    }
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const dialog = await openDialog(user, "保留已确定的结果", "全库重扫：保留已确定的结果？");
    await dialog.findByRole("list", { name: "依次执行" });
    expect(steps(dialog)).toEqual([
      ["程序扫描", "重新读取每个文件"],
      ["模型修正", `跳过：${reason}`],
      ["外部查询", "未确定的 3 张"],
      ["模型判断", `跳过：${reason}`],
    ]);
    expect(dialog.getByRole<HTMLButtonElement>("button", { name: "开始重扫" }).disabled).toBe(false);
  });

  it("进行中显示步骤、剩余数和等待原因，锁住三个单独重做，停止后恢复入口", async () => {
    const { api, curation } = setup();
    const run = scanRun();
    curation.redo.run = {
      ...run,
      stage: "corrections",
      stage_index: 1,
      reason: "已到每日模型用量上限",
      stages: [
        { name: "scan", state: "done", remaining: null },
        { name: "corrections", state: "running", remaining: 6 },
        ...run.stages.slice(2),
      ],
    };
    const user = userEvent.setup();
    renderApp({ path: "/settings/library" });

    const table = await processing();
    expect(await table.findByText("第 2/4 步 模型修正（剩余 6 个目录） · 已到每日模型用量上限")).toBeTruthy();
    // 其他界面同步：流程条的识别一步与模型修正那一行都写重扫进度。
    const flow = within(screen.getByRole("list", { name: "曲库的处理流程" }));
    expect(flow.getByRole("link", { name: /^识别：/ }).getAttribute("aria-label")).toMatch(/全库重扫 2\/4 · 模型修正 · 剩余 6 个目录$/);
    expect(table.getByText("全库重扫中 · 剩余 6 个目录")).toBeTruthy();
    for (const [label, path] of redoCommands) {
      await processStart(table, label);
      const button = table.getByRole("button", { name: `开始${label}`, description: /^正在全库重扫/ });
      expect(button.getAttribute("aria-disabled")).toBe("true");
      await user.click(button);
      expect(api.requestsTo("POST", `${base}/${path}`)).toHaveLength(0);
    }
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(api.requestsTo("GET", `${base}/redo/preview`)).toHaveLength(0);
    await user.click(table.getByRole("button", { name: "停止全库重扫" }));
    expect(await table.findByText(/已停止$/)).toBeTruthy();
    expect(table.getByRole("button", { name: "开始保留已确定的结果" })).toBeTruthy();
    expect((await processStart(table, "全部重新查询")).getAttribute("aria-disabled")).toBeNull();
    const requests = api.requestsTo("POST", `${base}/redo-runs/${run.id}/cancel`);
    expect(requests).toHaveLength(1);
    expect(requests[0]?.body).toBeUndefined();
    expect(requests[0]?.headers.get("Idempotency-Key")).toMatch(uuid);
  });

  it("最近一次重扫失败时显示失败原因，仍可再次开始", async () => {
    const { curation } = setup();
    const finishedAt = "2026-01-01T00:03:00Z";
    curation.redo.run = { ...scanRun(), state: "failed", reason: "扫描未完成", finished_at: finishedAt };
    renderApp({ path: "/settings/library" });

    const table = await processing();
    expect(await table.findByText(`${formatDateTime(finishedAt)} 未完成`)).toBeTruthy();
    expect(table.getByText("全库重扫没做完：扫描未完成")).toBeTruthy();
    expect(table.getByRole("button", { name: "开始保留已确定的结果" })).toBeTruthy();
  });
});
