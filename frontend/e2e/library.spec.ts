import { sampleBody } from "../src/test/api-samples";
import { decodeRedoRun } from "../src/features/curation/api/decoders";
import { enableCuration } from "../src/test/curation-data";
import type { DiagnosticsPageDTO } from "../src/features/library/api/decoders";
import { expect, test } from "./support/fixtures";
import { expectNoHorizontalOverflow, expectNoSeriousViolations } from "./support/checks";
import { heading, uuidPattern } from "./support/locators";
import type { Page } from "@playwright/test";
import { chooseRootAction, openAddRoot, rootItem } from "./support/library";

const libraryTabs = (page: Page) => page.getByRole("navigation", { name: "曲库", exact: true });
const openRecords = (page: Page) => libraryTabs(page).getByRole("link", { name: "记录", exact: true }).click();

const scanTitle = (page: Page) => page.getByRole("heading", { level: 1, name: /的扫描$/ });
const scanHeader = (page: Page) => page.locator("header").filter({ has: scanTitle(page) });
const phaseTag = (page: Page) => scanHeader(page).getByRole("status");
const processing = (page: Page) => page.getByRole("region", { name: "全库处理", exact: true });
const scanStatus = (page: Page, name = "正在准备") => processing(page).getByRole("link", { name, exact: true });

test.describe("目录", () => {
  test("浏览并选择后添加", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/library");
    const dialog = await openAddRoot(page);
    const input = dialog.getByRole("combobox", { name: "目录路径" });
    await input.click();
    const browser = page.getByRole("dialog", { name: "选择文件夹" });
    await expect(browser).toBeVisible();
    await browser.getByRole("button", { name: "music", exact: true }).click();
    await browser.getByRole("button", { name: "classical-a", exact: true }).click();
    await expect(browser.getByRole("button", { name: "上一级" })).toBeVisible();
    await expect(browser.getByRole("button", { name: "选择 album", exact: true })).toBeVisible();
    await expectNoSeriousViolations(page, "打开文件夹浏览器");
    await browser.getByRole("button", { name: "选择 album", exact: true }).click();

    await expect(browser).toBeHidden();
    await expect(input).toHaveValue("/music/classical-a/album");
    await expect(input).toBeFocused();
    await expect(input).toHaveAttribute("aria-expanded", "false");
    await dialog.getByRole("button", { name: "添加目录", exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText(/已添加目录“album”/)).toBeVisible();
    await expect(rootItem(page, "album")).toBeVisible();
    expect(mock.callsTo("POST", "/api/v1/library-roots").map((call) => call.body)).toEqual([{ path: "/music/classical-a/album" }]);
  });

  test("添加目录：路径被拒绝显示在字段旁，添加成功出现在列表与操作记录，写请求带幂等键", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/library");
    await expect(heading(page, "曲库")).toBeVisible();
    await expect(rootItem(page, "classical-a")).toBeVisible();

    // 被拒绝：错误在路径框旁，对话框不关、输入保留。
    const dialog = await openAddRoot(page);
    await dialog.getByLabel("目录路径").fill("/etc");
    await dialog.getByRole("button", { name: "添加目录", exact: true }).click();
    await expect(dialog.getByText(/音乐目录默认挂载在 \/music/)).toBeVisible();
    await expect(dialog.getByLabel("目录路径")).toHaveValue("/etc");

    await dialog.getByLabel("目录路径").fill("/music/new-album");
    await dialog.getByRole("button", { name: "添加目录", exact: true }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByText(/已添加目录“new-album”/)).toBeVisible();
    await expect(rootItem(page, "new-album")).toBeVisible();
    // 成功后输入已清空：再打开对话框是空的路径框。
    await openAddRoot(page);
    await expect(dialog.getByLabel("目录路径")).toHaveValue("");
    await dialog.getByRole("button", { name: "取消", exact: true }).click();
    await expect(dialog).toBeHidden();
    await openRecords(page);
    await page.getByRole("navigation", { name: "记录" }).getByRole("link", { name: "目录操作" }).click();
    await expect(page.getByRole("table", { name: "目录操作记录" }).getByRole("row").nth(1)).toContainText("新增");

    const created = mock.callsTo("POST", "/api/v1/library-roots").filter((call) => (call.body as { path: string }).path === "/music/new-album");
    expect(created).toHaveLength(1);
    expect(created[0]?.idempotencyKey).toMatch(uuidPattern);
  });

  test("停用要确认，恢复直接执行；写请求带 revision 与幂等键", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/library");
    await chooseRootAction(page, "classical-a", "停用目录");
    const dialog = page.getByRole("dialog", { name: "停用目录“classical-a”？" });
    await expect(dialog).toContainText("恢复后即可再次播放");
    await dialog.getByRole("button", { name: "停用目录" }).click();
    await expect(page.getByText(/已停用目录“classical-a”/)).toBeVisible();
    await expect(dialog).toBeHidden();
    await expect(rootItem(page, "classical-a")).toContainText("已停用");

    const [disable] = mock.callsTo("PATCH", /\/library-roots\/[^/]+$/);
    expect(disable?.body).toEqual({ status: "disabled", expected_revision: 1 });
    expect(disable?.idempotencyKey).toMatch(uuidPattern);

    await chooseRootAction(page, "classical-b", "恢复目录");
    await expect(page.getByText(/已恢复目录“classical-b”/)).toBeVisible();
    // 正常的目录不挂状态标签，只有停用的标“已停用”。
    await expect(rootItem(page, "classical-b")).not.toContainText("已停用");
    expect(mock.callsTo("POST", /\/restore$/)[0]?.body).toEqual({ expected_revision: 2 });
  });

  test("目录在确认期间被别处改动（409）：提示目录已变化并刷新列表", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/library");
    await chooseRootAction(page, "classical-a", "停用目录");
    const dialog = page.getByRole("dialog");
    await expect(dialog).toBeVisible();
    mock.roots = mock.roots.map((root) => (root.name === "classical-a" ? { ...root, revision: 7 } : root));

    await dialog.getByRole("button", { name: "停用目录" }).click();
    await expect(page.getByRole("alert").filter({ hasText: "目录已发生变化，列表已刷新" })).toBeVisible();
    await expect(dialog).toBeHidden();
    await expect(rootItem(page, "classical-a")).not.toContainText("已停用");
  });
});

test.describe("扫描记录", () => {
  test("翻页写进地址；后退、前进与刷新都重新显示对应的页；页码超出末页时替换为末页", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.seedHistory(45);
    await page.goto("/settings/library?tab=records");
    const nav = () => page.getByRole("navigation", { name: "扫描记录分页" });
    const rows = () => page.getByRole("table", { name: "扫描记录" }).getByRole("row");
    await expect(nav().locator('[aria-current="page"]')).toContainText("第 1 / 3 页");
    await expect(rows()).toHaveCount(21);

    await nav().getByRole("link", { name: "下一页" }).click();
    await expect(page).toHaveURL(/\/settings\/library\?tab=records&scan_page=2$/);
    await expect(nav().locator('[aria-current="page"]')).toContainText("第 2 / 3 页");

    await page.goBack();
    await expect(page).toHaveURL(/\/settings\/library\?tab=records$/);
    await expect(nav().locator('[aria-current="page"]')).toContainText("第 1 / 3 页");
    await page.goForward();
    await expect(nav().locator('[aria-current="page"]')).toContainText("第 2 / 3 页");
    await page.reload();
    await expect(nav().locator('[aria-current="page"]')).toContainText("第 2 / 3 页");

    // 超出末页：用替换历史的方式改到末页，后退不会回到越界的页码。
    await page.goto("/settings/library?tab=records&scan_page=99");
    await expect(page).toHaveURL(/\/settings\/library\?tab=records&scan_page=3$/);
    await expect(nav().locator('[aria-current="page"]')).toContainText("第 3 / 3 页");
    await expect(rows()).toHaveCount(6);
  });

  test("记录显示最新的在前、状态与诊断数，就地扫描改动后可进详情查看终态", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.seedHistory(3);
    await page.clock.install();
    await page.goto("/settings/library?tab=records");
    const table = page.getByRole("table", { name: "扫描记录" });
    await expect(table.getByRole("row")).toHaveCount(4);
    await expect(table.getByRole("row").nth(1)).toContainText("不完整");

    await libraryTabs(page).getByRole("link", { name: "目录与扫描" }).click();
    await processing(page).getByRole("button", { name: "扫描改动" }).click();
    await expect(page).toHaveURL(/\/settings\/library$/);
    await scanStatus(page).click();
    await expect(scanTitle(page)).toBeVisible();
    await expect(async () => {
      await page.clock.fastForward(2000);
      await expect(phaseTag(page)).toHaveText("成功", { timeout: 500 });
    }).toPass({ timeout: 10_000 });
    await page.getByRole("link", { name: "返回曲库" }).click();
    await openRecords(page);

    await expect(table.getByRole("row")).toHaveCount(5);
    const newest = table.getByRole("row").nth(1);
    await expect(newest).toContainText("成功");
    await expect(table.getByRole("columnheader", { name: "触发" })).toBeVisible();
    await expect(newest.getByRole("cell", { name: "手动开始" })).toBeVisible();
    const detail = newest.getByRole("link", { name: /^查看详情（.+ 开始的扫描）$/ });
    await expect(detail).toHaveText("");
    await expect(detail.locator("svg")).toBeVisible();
    await expect(newest).not.toContainText("进行中");
  });
});

test("全库处理在 375 和 1280 宽度下无横向溢出或严重无障碍问题，宽屏名称与现状列对齐", async ({ page, backend }) => {
  const { curation } = await backend.start({ signedInAs: "curator" });
  enableCuration(curation);
  curation.releases = { total: 12345, processed: 10340, matched: 8489, unmatched: 1203, conflict: 648, try_later: 345, query_error: 117, recheckable: 1968 };
  curation.model.items = { ...curation.model.items, shelved: 123 };
  curation.corrections.progress = { ...curation.corrections.progress, shelved: 24, pause_reason: "correction_rejections", rejection_rate: 0.31 };
  curation.redo.run = decodeRedoRun(sampleBody("curation/redo-run-cancel")).run;

  for (const width of [375, 1280]) {
    await test.step(`${width} 像素`, async () => {
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/settings/library");
      const card = processing(page);
      await expect(card.getByRole("heading", { level: 2, name: "全库处理" })).toBeVisible();
      await expect(card.getByRole("link", { name: "有冲突 648" })).toBeVisible();
      await expect(card.getByText("搁置 123 项")).toBeVisible();
      await expect(card.getByText("已暂停：核对时被拒绝的比例过高（31%）")).toBeVisible();
      await expect(card.getByRole("button", { name: "继续修正" })).toBeEnabled();
      await page.evaluate(() => document.fonts.ready);
      if (width === 1280) {
        const list = card.getByRole("list", { name: "全库处理" });
        const rows = list.getByRole("listitem");
        const columns = [
          ["程序扫描", page.getByText("还没有扫描过", { exact: true })],
          ["模型修正", page.getByText("已暂停：核对时被拒绝的比例过高（31%）", { exact: true })],
          ["外部查询", page.getByText(/^未匹配 1,203 ·/)],
          ["模型判断", page.getByText("搁置 123 项", { exact: true })],
          ["全库重扫", page.getByText(/已停止$/)],
          ["写入文件标签", page.getByText("还没有允许写入的目录", { exact: true })],
          ["每天自动扫描", page.getByRole("combobox", { name: "自动扫描时间" })],
        ] as const;
        await expect(rows).toHaveCount(columns.length);
        const positions = await Promise.all(columns.map(async ([name, status], index) => {
          const row = rows.nth(index);
          const label = row.getByText(name, { exact: true });
          const current = row.locator(status);
          await expect(current).toBeVisible();
          const [nameBox, statusBox] = await Promise.all([label.boundingBox(), current.boundingBox()]);
          if (nameBox === null || statusBox === null) throw new Error(`无法测量${name}行`);
          return { nameX: nameBox.x, statusX: statusBox.x };
        }));
        for (const [column, xs] of [
          ["名称", positions.map(({ nameX }) => nameX)],
          ["现状", positions.map(({ statusX }) => statusX)],
        ] as const) {
          expect(Math.max(...xs) - Math.min(...xs), `${column}列左边缘`).toBeLessThanOrEqual(1);
        }
      }
      await expectNoHorizontalOverflow(page, `全库处理 ${width}`);
      expect(await card.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(0);
      await expectNoSeriousViolations(page, `全库处理 ${width}`);
    });
  }

  await test.step("1280 像素下扫描改动和停用的重新判断都有悬停说明", async () => {
    const card = processing(page);
    const scan = card.getByRole("button", { name: "开始扫描改动", exact: true });
    const scanTip = page.getByText("只读取新增、更改和删除的文件，跳过未更改的文件，速度较快", { exact: true }).filter({ visible: true });
    await expect(scan).toBeEnabled();
    await expect(scanTip).toHaveCount(0);
    await scan.hover();
    await expect(scanTip).toBeVisible();
    await expect(scanTip).toHaveAttribute("aria-hidden", "true");

    curation.model.items = { ...curation.model.items, shelved: 0 };
    await page.reload();
    const judgement = card.getByRole("button", { name: "开始重新判断", exact: true });
    const judgementTip = page.getByText("将模型多次尝试仍无结论的项（搁置项）重新加入队列，让模型再次判断", { exact: true }).filter({ visible: true });
    await expect(judgement).toHaveAttribute("aria-disabled", "true");
    await expect(judgementTip).toHaveCount(0);
    await judgement.hover();
    await expect(judgementTip).toBeVisible();
  });
});

test("全库处理在 390 像素下显示七行，全库重扫确认框通过 axe 并可开始和停止", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  enableCuration(mock.curation);
  mock.curation.redo.reset = { operations: 120 };
  mock.curation.redo.corrections = { scopes: 28 };
  mock.curation.redo.query = { unsettled: 12, all: 734, excluded: 16, available: true, reason: null };
  mock.curation.redo.judgement = { unsettled: 32, all: 175, untraceable: 4 };
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/settings/library");

  const card = processing(page);
  const rows = card.getByRole("list", { name: "全库处理" }).getByRole("listitem");
  const names = ["程序扫描", "模型修正", "外部查询", "模型判断", "全库重扫", "写入文件标签", "每天自动扫描"];
  await expect(rows).toHaveCount(names.length);
  for (const [index, name] of names.entries()) {
    await expect(rows.nth(index).getByText(name, { exact: true })).toBeVisible();
  }
  await page.evaluate(() => document.fonts.ready);
  await expectNoHorizontalOverflow(page, "全库处理 390");
  expect(await card.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(0);
  await expectNoSeriousViolations(page, "全库处理 390");

  await card.getByRole("combobox", { name: "全库重扫的做法" }).selectOption({ label: "撤销全部整理，从头重做" });
  await card.getByRole("button", { name: "开始撤销全部整理，从头重做", exact: true }).click();
  const dialog = page.getByRole("dialog", { name: "全库重扫：撤销全部整理，从头重做？" });
  await expect(dialog.getByRole("button", { name: "取消" })).toBeFocused();
  const steps = dialog.getByRole("list", { name: "依次执行" }).getByRole("listitem");
  await expect(steps).toHaveText([
    "备份备份整个曲库，作为恢复用的退路",
    "撤销整理结果撤销 120 项整理操作",
    "程序扫描重新读取每个文件",
    "模型修正全部目录",
    "外部查询全部专辑从头匹配",
    "模型判断重做后新产生的待定项",
  ]);
  const warning = dialog.getByRole("status").filter({ hasText: /将撤销全部整理结果.*只能从备份恢复/ });
  await expect(warning).toBeVisible();
  await expect(warning).toHaveAttribute("data-tone", "warning");
  const bounds = await dialog.evaluate((element) => {
    const { left, right } = element.getBoundingClientRect();
    return { left, right, width: window.innerWidth, overflow: element.scrollWidth - element.clientWidth };
  });
  expect(bounds.left).toBeGreaterThanOrEqual(0);
  expect(bounds.right).toBeLessThanOrEqual(bounds.width);
  expect(bounds.overflow).toBeLessThanOrEqual(0);
  await expectNoSeriousViolations(page, "全库重扫确认框 390");

  await dialog.getByRole("button", { name: "开始重扫" }).click();
  await expect(dialog).toBeHidden();
  await expect(card.getByText("第 1/6 步 备份")).toBeVisible();
  const [started] = mock.callsTo("POST", "/api/v1/admin/curation/redo-runs");
  expect(started?.body).toEqual({ mode: "redo_settled" });
  expect(started?.idempotencyKey).toMatch(uuidPattern);
  const runId = mock.curation.redo.run?.id;
  expect(runId).toMatch(uuidPattern);
  await card.getByRole("button", { name: "停止全库重扫" }).click();
  await expect(card.getByText(/已停止$/)).toBeVisible();
  const [canceled] = mock.callsTo("POST", `/api/v1/admin/curation/redo-runs/${runId}/cancel`);
  expect(canceled?.idempotencyKey).toMatch(uuidPattern);
});

test.describe("扫描", () => {
  test("每天自动扫描：显示开关，改整点后保存整份设置", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.seedScan({ trigger: "scheduled", status: "succeeded", finished_at: "2026-01-02T00:01:00Z" });
    await page.goto("/settings/library");
    const card = processing(page);
    await expect(card.getByRole("switch", { name: "每天自动扫描" })).toBeChecked();
    const hour = card.getByRole("combobox", { name: "自动扫描时间" });
    await hour.selectOption("6");
    await expect.poll(() => mock.callsTo("PUT", "/api/v1/scan-schedule").map((call) => call.body)).toEqual([{ enabled: true, hour: 6 }]);
    await expect(hour).toHaveValue("6");

    await openRecords(page);
    const history = page.getByRole("region", { name: "扫描记录", exact: true });
    await expect(history.getByRole("cell", { name: "每天自动扫描" }).locator("svg")).toBeVisible();

    if (process.env["ROOMUSIC_S11_SCREENSHOTS"] === "1") {
      for (const width of [1440, 375]) {
        await page.setViewportSize({ width, height: 1000 });
        await page.evaluate(() => document.fonts.ready);
        await libraryTabs(page).getByRole("link", { name: "目录与扫描" }).click();
        await card.screenshot({ path: `/tmp/roomusic-s11-shots/scan-section-${width}.png` });
        await openRecords(page);
        await history.screenshot({ path: `/tmp/roomusic-s11-shots/scan-history-${width}.png` });
      }
    }
  });

  test("扫描改动后在曲库显示正在准备，再进入详情轮询至成功", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.clock.install();
    await page.goto("/settings/library");
    const section = processing(page);
    await section.getByRole("button", { name: "扫描改动" }).click();

    await expect(section.getByRole("button", { name: "停止扫描" })).toBeVisible();
    await expect(page).toHaveURL(/\/settings\/library$/);
    await scanStatus(page).click();
    await expect(scanTitle(page)).toBeVisible();
    await expect(page).toHaveURL(/\/settings\/library\/scans\/[0-9a-f-]{36}$/);
    await expect(phaseTag(page)).toHaveText("运行中");
    const progress = page.getByRole("progressbar", { name: "扫描进度" });
    await expect(progress).toHaveAttribute("aria-valuetext", "正在准备");
    await expect(progress).not.toHaveAttribute("aria-valuenow");

    // 每次快进 2 秒触发一次轮询；受控后端在第二次读取时把扫描置为终态。
    await expect(async () => {
      await page.clock.fastForward(2000);
      await expect(phaseTag(page)).toHaveText("成功", { timeout: 500 });
    }).toPass({ timeout: 10_000 });
    await expect(progress).toHaveCount(0);
    await expect(page.getByText("本次扫描未发现需要检查的问题。")).toBeVisible();

    const scanReads = () => mock.callsTo("GET", /\/api\/v1\/scans\/[0-9a-f-]{36}$/).length;
    const settled = scanReads();
    await page.clock.fastForward(30_000);
    await expect.poll(scanReads).toBe(settled);

    // 回到扫描目录页：没有活动扫描，可以再次开始。
    await page.getByRole("link", { name: "返回曲库" }).click();
    await expect(processing(page).getByRole("button", { name: "扫描改动" })).toBeVisible();
  });

  test("扫描不完整：说明没扫到的曲目保持原样，诊断按类别显示相对路径", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.scanOutcome = "incomplete";
    await page.clock.install();
    await page.goto("/settings/library");
    await processing(page).getByRole("button", { name: "扫描改动" }).click();
    await scanStatus(page).click();
    await expect(async () => {
      await page.clock.fastForward(2000);
      await expect(phaseTag(page)).toHaveText("不完整", { timeout: 500 });
    }).toPass({ timeout: 10_000 });

    await expect(scanHeader(page)).toContainText("部分目录未扫描完成，其中的曲目保持不变。");
    const diagnostics = page.getByRole("region", { name: /^诊断/ });
    await expect(diagnostics.getByRole("heading", { level: 3, name: /^目录不可用/ })).toBeVisible();
    await expect(diagnostics.getByRole("heading", { level: 3, name: /^格式暂不支持/ })).toBeVisible();
    await expect(diagnostics.getByRole("listitem").filter({ hasText: "broken.flac" })).toContainText("音频格式暂不支持");
    await expect(diagnostics).not.toContainText("/");
  });

  test("就地停止扫描，详情显示“取消请求中”后读到已取消，诊断可手动刷新", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    const scan = mock.seedScan({}, true);
    mock.diagnostics.set(scan.id, sampleBody("scans/diagnostics") as DiagnosticsPageDTO);
    await page.clock.install();
    await page.goto("/settings/library");
    const section = processing(page);
    await section.getByRole("button", { name: "停止扫描" }).click();
    await expect(section.getByRole("button", { name: "正在停止扫描…" })).toBeDisabled();
    const stopping = scanStatus(page, "正在停止");
    await expect(stopping).toHaveAttribute("href", `/settings/library/scans/${scan.id}`);
    await expect(page).toHaveURL(/\/settings\/library$/);
    expect(mock.callsTo("POST", `/api/v1/scans/${scan.id}/cancel`)).toHaveLength(1);
    await stopping.click();
    await expect(phaseTag(page)).toHaveText("取消请求中");
    await expect(scanHeader(page)).toContainText("正在取消，当前步骤完成后将停止");
    await expect(page.getByRole("button", { name: "取消扫描" })).toHaveCount(0);

    await expect(async () => {
      await page.clock.fastForward(2000);
      await expect(phaseTag(page)).toHaveText("已取消", { timeout: 500 });
    }).toPass({ timeout: 10_000 });
    await expect(scanHeader(page)).toContainText("未扫描的曲目保持不变");

    const before = mock.callsTo("GET", `/api/v1/scans/${scan.id}/diagnostics`).length;
    await page.getByRole("button", { name: "刷新诊断" }).click();
    await expect.poll(() => mock.callsTo("GET", `/api/v1/scans/${scan.id}/diagnostics`).length).toBeGreaterThan(before);
  });

  test("扫描 ID 不是 UUID 或服务器没有这个扫描：显示“扫描不存在”", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/library/scans/not-a-uuid");
    await expect(heading(page, "扫描不存在")).toBeVisible();
    expect(mock.calls.filter((call) => call.path.startsWith("/api/v1/scans/"))).toHaveLength(0);

    await page.goto("/settings/library/scans/00000000-0000-4000-8000-0000000000ff");
    await expect(heading(page, "扫描不存在")).toBeVisible();
    await expect(page.getByRole("link", { name: "返回曲库" })).toBeVisible();
    await page.getByRole("navigation", { name: "设置", exact: true }).getByRole("link", { name: "曲库" }).click();
    await expect(heading(page, "曲库")).toBeVisible();
  });
});
