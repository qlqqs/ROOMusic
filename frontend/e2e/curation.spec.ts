import type { Page } from "@playwright/test";
import { enableCuration, seedBatch, seedSuppression } from "../src/test/curation-data";
import { seedAutoOperation } from "../src/test/governance-data";
import { expectMinimumFontSize, expectNoHorizontalOverflow, expectNoSeriousViolations } from "./support/checks";
import type { ApiMock } from "./support/api-mock";
import { expect, test } from "./support/fixtures";
import { installStewardMock } from "./support/steward";

const BATCH = "00000000-0000-4000-8000-0000000000b1";

/** 一批两条外部对应与一条标记；进度显示正在整理。 */
function seedCuration(mock: ApiMock) {
  enableCuration(mock.curation);
  mock.curation.state = "running";
  mock.curation.releases = { total: 12, processed: 5, matched: 4, unmatched: 0, conflict: 1, try_later: 0, query_error: 0, recheckable: 1 };
  seedBatch(mock.curation, { id: BATCH, openedAt: "2026-01-05T00:00:00Z" });
  const [first, second] = mock.groups;
  for (const group of [first, second]) {
    if (group === undefined) throw new Error("缺少专辑种子");
    seedAutoOperation(mock.governance, {
      type: "external_link",
      releaseId: group.representative.id,
      provider: "musicbrainz",
      basis: "MusicBrainz 发行，依据条码；这是一段很长很长的依据文字，用来检查窄屏下的换行不会撑出横向滚动",
      batchId: BATCH,
      changes: {
        kind: "external_link",
        source: "musicbrainz",
        method: "barcode",
        confidence: "certain",
        external: { title: `${group.representative.title}（外部发行的名字也可能很长很长）`, artist: "Sample Artist", date: "2015-03-02", country: "JP" },
        links: [{ object_type: "release", object_id: group.representative.id, external_id: "11111111-1111-4111-8111-111111111111" }],
      },
    });
  }
  seedSuppression(mock.curation, {
    id: "00000000-0000-4000-8000-0000000000d1",
    target_type: "release",
    target_id: first?.representative.id ?? "",
    subject: "label",
    value: { mode: "set", value: "A Very Long Label Name That Should Wrap Anywhere Without Overflowing The Card" },
    operation_id: null,
    created_at: "2026-01-05T00:00:00Z",
  });
}

const curationPath = "/settings/background";
const settingsNav = (page: Page) => page.getByRole("navigation", { name: "设置", exact: true });
const libraryTabs = (page: Page) => page.getByRole("navigation", { name: "曲库", exact: true });

for (const width of [1440, 375, 390]) {
  test(`自动整理设置 ${width}：整理、来源、记录与确认对话框的布局`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    const mock = await backend.start({ signedInAs: "curator" });
    seedCuration(mock);
    await page.goto(curationPath);
    await expect(page.getByRole("heading", { name: "后台处理", exact: true, level: 1 })).toBeVisible();
    const queues = page.getByRole("table", { name: "后台队列的状态、剩余与预计时间" });
    await expect(queues.getByRole("rowheader", { name: "插件识别" })).toBeVisible();
    await expect(queues.getByRole("row", { name: /^模型修正 / }).getByRole("cell", { name: "2 个目录" })).toBeVisible();
    await expect(queues.getByRole("rowheader", { name: "响度分析" })).toBeVisible();
    await expect(page.getByRole("region", { name: "模型整理", exact: true })).toBeVisible();
    await expectNoHorizontalOverflow(page, `自动整理 ${width}`);
    await expectNoSeriousViolations(page, `自动整理 ${width}`);
    await expectMinimumFontSize(page, `自动整理 ${width}`);

    // AcoustID 的两把密钥：就地填写的输入框与保存后的末四位都不撑出横向滚动。
    await page.getByRole("link", { name: "管理外部来源" }).click();
    const sources = page.getByRole("region", { name: "外部来源", exact: true });
    for (const [label, value] of [["应用密钥", "abcdEFGH1234"], ["用户密钥", "userKEY9876"]] as const) {
      const input = sources.getByLabel(label, { exact: true });
      await input.fill(value);
      await expectNoHorizontalOverflow(page, `${label}输入框 ${width}`);
      await sources.getByRole("button", { name: `保存 AcoustID 的${label}` }).click();
      const saved = sources.getByRole("button", { name: `更换 AcoustID 的${label}` });
      await expect(saved.getByText(value.slice(-4), { exact: true })).toBeVisible();
      await expect(saved).toHaveAccessibleDescription(new RegExp(`已保存，末四位 ${value.slice(-4)}`));
    }
    await expectNoHorizontalOverflow(page, `应用密钥 ${width}`);

    // 关掉再打开：打开前的确认框在视野内、不溢出。
    await settingsNav(page).getByRole("link", { name: "后台处理" }).click();
    await page.getByRole("switch", { name: "自动整理" }).click();
    await expect(page.getByRole("button", { name: "暂停自动整理" })).toHaveCount(0);
    await page.getByRole("switch", { name: "自动整理" }).click();
    const consent = page.getByRole("dialog", { name: "启用自动整理？" });
    await expect(consent).toBeVisible();
    expect(await consent.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(0);
    await expectNoSeriousViolations(page, `打开确认 ${width}`);
    await consent.getByRole("button", { name: "启用" }).click();
    await expect(page.getByRole("button", { name: "暂停自动整理" })).toBeVisible();

    // 撤销这一批：对话框不溢出，完成后写出权威总数，只发一段请求。
    await settingsNav(page).getByRole("link", { name: "曲库" }).click();
    await libraryTabs(page).getByRole("link", { name: "记录" }).click();
    const records = page.getByRole("navigation", { name: "记录", exact: true });
    await records.getByRole("link", { name: "已忽略" }).click();
    await expect(page.getByRole("region", { name: "已忽略", exact: true })).toBeVisible();
    await records.getByRole("link", { name: "整理批次" }).click();
    await expect(page.getByRole("table", { name: "自动整理的批次" }).getByRole("row")).toHaveCount(2);
    await page.getByRole("button", { name: /开始的批次的操作/ }).click();
    await page.getByRole("menuitem", { name: "撤销此批次" }).click();
    const dialog = page.getByRole("dialog", { name: "撤销此批次？" });
    await expect(dialog).toBeVisible();
    expect(await dialog.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(0);
    await dialog.getByRole("button", { name: "撤销" }).click();
    await expect(page.getByText(/此批次共 2 条，已撤销 2 条/)).toBeVisible();
    expect(mock.callsTo("POST", "/api/v1/admin/curation/reverts")).toHaveLength(1);
    await expectNoHorizontalOverflow(page, `自动整理撤销后 ${width}`);
  });
}

for (const width of [1440, 390]) {
  test(`模型整理 ${width}：用量、设置与会话入口的布局`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    const mock = await backend.start({ signedInAs: "curator" });
    seedCuration(mock);
    mock.curation.model = {
      state: "running",
      unavailableReason: null,
      effectiveModel: "a-very-long-provider/model-name-that-should-wrap-2026-11",
      today: { input_tokens: 3_200_000, output_tokens: 800_000, cached_input_tokens: 1_600_000, cache_write_tokens: 100_000 },
      items: { in_progress: 5, shelved: 2, waiting_human: 0, waiting_model: 41 },
    };
    mock.curation.corrections.progress.waiting = 3;
    mock.curation.conversations = [
      {
        created_at: "2026-01-05T08:00:00Z",
        id: "00000000-0000-4000-9000-000000000099",
        item_counts: { in_progress: 5 },
        kind: "curation",
        last_read_at: null,
        last_run_finished_at: null,
        mode: "steward",
        model: "",
        pending_item_count: 0,
        run_status: "running",
        status: "running",
        title: "自动整理 01-05 08:00",
        unread: false,
        updated_at: "2026-01-05T08:10:00Z",
      },
    ];
    await page.goto(curationPath);
    const model = page.getByRole("region", { name: "模型整理", exact: true });
    await expect(model.getByRole("progressbar", { name: "今天的用量" })).toBeVisible();
    const input = model.getByRole("img", { name: "输入（不含缓存） 1,500,000 token", exact: true });
    const output = model.getByRole("img", { name: "输出 800,000 token", exact: true });
    const cacheRead = model.getByRole("img", { name: "缓存读取 1,600,000 token，命中 50%", exact: true });
    const cacheWrite = model.getByRole("img", { name: "缓存创建 100,000 token", exact: true });
    for (const [cell, text] of [[input, "1.5M"], [output, "800K"], [cacheRead, "1.6M"], [cacheWrite, "100K"]] as const) {
      await expect(cell.getByText(text, { exact: true })).toBeVisible();
    }
    const top = (cell: typeof input) => cell.evaluate((element) => element.getBoundingClientRect().top);
    const [inputY, outputY, cacheReadY, cacheWriteY] = await Promise.all([top(input), top(output), top(cacheRead), top(cacheWrite)]);
    expect(inputY).toBe(outputY);
    expect(cacheReadY).toBe(cacheWriteY);
    expect(cacheReadY).toBeGreaterThan(inputY);
    await expect(model.getByText("搁置项", { exact: true })).toBeVisible();
    await expect(model.getByRole("link", { name: "自动整理 01-05 08:00" })).toBeVisible();
    await expectNoHorizontalOverflow(page, `模型判断 ${width}`);
    await expectNoSeriousViolations(page, `模型判断 ${width}`);
    await expectMinimumFontSize(page, `模型判断 ${width}`);
  });
}

test("Agent 模型用途里的整理：模型选中即保存；限额折叠，展开后未改动时保存按钮不可用，回车只保存已改字段", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  seedCuration(mock);
  await installStewardMock(page);
  // 保存慢一点，经过“正在保存”的停用状态：这期间与之后焦点都留在按钮上。
  await page.route("**/api/v1/admin/curation/settings", async (route) => {
    if (route.request().method() === "PUT") await new Promise((resolve) => setTimeout(resolve, 300));
    await route.fallback();
  });
  await page.goto("/settings/agent");
  const model = page.getByRole("region", { name: "模型用途", exact: true });
  const writes = () => mock.callsTo("PUT", "/api/v1/admin/curation/settings").map(({ body }) => body);
  await model.getByRole("button", { name: "整理模型：与对话相同" }).click();
  await page.getByRole("combobox", { name: "整理模型" }).fill("curation-model");
  await page.keyboard.press("Enter");
  const picked = model.getByRole("button", { name: "整理模型：curation-model" });
  await expect(picked).toHaveAttribute("aria-busy", "true");
  await expect(picked).not.toHaveAttribute("aria-busy");
  await expect(picked).toBeFocused();
  expect(writes()).toEqual([{ model: "curation-model" }]);

  const limits = model.getByRole("button", { name: "整理限额" });
  await expect(limits).toHaveAttribute("aria-expanded", "false");
  await expect(model.getByText("同时 4 项，每天 10M token")).toBeVisible();
  await limits.click();
  const concurrency = model.getByRole("spinbutton", { name: "同时运行" });
  const save = model.getByRole("button", { name: "保存", exact: true });
  await expect(concurrency).toHaveValue("4");
  await expect(save).toBeDisabled();
  await concurrency.fill("8");
  await concurrency.press("Tab");
  await expect(model.getByText("有未保存的更改")).toBeVisible();
  expect(writes()).toHaveLength(1);
  await concurrency.press("Enter");
  await expect(save).toBeDisabled();
  await expect(concurrency).toHaveValue("8");
  expect(writes()).toEqual([{ model: "curation-model" }, { model_concurrency: 8 }]);
  await expect(page.getByRole("region", { name: "提示" }).getByText("已保存").first()).toBeVisible();
  await expectNoSeriousViolations(page, "Agent 整理模型");
});

test("操作记录按批次筛选：依据换行、不溢出（375）", async ({ page, backend }) => {
  await page.setViewportSize({ width: 375, height: 900 });
  const mock = await backend.start({ signedInAs: "curator" });
  seedCuration(mock);
  await page.goto(`/settings/operations?batch=${BATCH}`);
  await expect(page.getByText("只显示此批次自动整理的记录。")).toBeVisible();
  await expect(page.getByText(/^依据：MusicBrainz 发行/).first()).toBeVisible();
  await expectNoHorizontalOverflow(page, "按批次筛选的操作记录 375");
  await expectNoSeriousViolations(page, "按批次筛选的操作记录 375");
});

test("成员打开旧自动整理地址时重定向到后台处理权限页，不请求整理接口", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "listener" });
  await page.goto("/settings/curation");
  await expect(page).toHaveURL(/\/settings\/background$/);
  await expect(page.getByRole("heading", { name: "需要管理员权限", level: 1 })).toBeVisible();
  expect(mock.calls.filter((call) => call.path.startsWith("/api/v1/admin/curation"))).toHaveLength(0);
});
