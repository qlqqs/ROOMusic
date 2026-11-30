import type { Page } from "@playwright/test";
import { decodeScan } from "../src/features/library/api/decoders";
import { sampleBody } from "../src/test/api-samples";
import { candidateGood, candidateMismatch, conflictAlbumTitle, seedMatches } from "../src/test/matches-data";
import { expectMinimumFontSize, expectNoDocumentScroll, expectNoHorizontalOverflow, expectNoSeriousViolations } from "./support/checks";
import { expect, test } from "./support/fixtures";
import { heading } from "./support/locators";
import { installStewardMock } from "./support/steward";
import { expectStewardHandoff } from "./support/steward-handoff";

const matchesTabs = (page: Page) => page.getByRole("navigation", { name: "外部匹配", exact: true });
const libraryTabs = (page: Page) => page.getByRole("navigation", { name: "曲库", exact: true });
const queue = (page: Page) => page.getByRole("region", { name: "有冲突的专辑" });
const correctionToggle = (page: Page) => page.getByRole("button", { name: /^《潮间带》的 \d+ 项修正$/ });
const localDetail = (page: Page) => page.getByRole("article", { name: conflictAlbumTitle });
const selectionPath = (release: string) => `/api/v1/admin/curation/releases/${release}/match-selection`;

async function checkLayout(page: Page, label: string) {
  await page.evaluate(() => document.fonts.ready);
  await expectNoHorizontalOverflow(page, label);
  await expectNoDocumentScroll(page, label);
  await expectNoSeriousViolations(page, label);
  await expectMinimumFontSize(page, label);
}

const matchScenes = [
  { name: "有冲突", count: 2, path: "/matches", ready: (page: Page) => queue(page).getByRole("link", { name: /^潮线以北/ }) },
  { name: "放宽匹配", count: 2, path: "/matches?tab=relaxed", ready: (page: Page) => page.getByRole("table").getByRole("link", { name: "远处的灯" }) },
  { name: "模型修正", count: 1, path: "/matches?tab=corrections", ready: correctionToggle },
];

const libraryScenes = [
  { name: "目录与扫描", path: "/settings/library", ready: (page: Page) => page.getByRole("button", { name: "扫描改动" }) },
  { name: "自动整理", path: "/settings/library?tab=curation", ready: (page: Page) => page.getByRole("region", { name: "模型判断" }) },
  { name: "外部来源", path: "/settings/library?tab=sources", ready: (page: Page) => page.getByRole("switch", { name: "MusicBrainz" }) },
  { name: "记录", path: "/settings/library?tab=records", ready: (page: Page) => page.getByRole("table", { name: "扫描记录" }) },
];

test("只有冲突列表显示交给管家，点击预填当前类别的提示", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  seedMatches(mock.curation, mock);
  const steward = await installStewardMock(page, { displayName: "管家" });
  await page.goto("/matches?category=structure");
  await expectStewardHandoff(page, queue(page).getByRole("button", { name: "交给管家" }), steward, "处理外部匹配页有冲突的专辑（类别：曲目结构对不上）");

  for (const name of [/^放宽匹配/, /^模型修正/]) {
    const tab = matchesTabs(page).getByRole("link", { name });
    await tab.click();
    await expect(tab).toHaveAttribute("aria-current", "page");
    await expect(page.getByRole("button", { name: "交给管家" })).toHaveCount(0);
  }
});

for (const width of [1440, 800, 375]) {
  for (const { name, path, count, ready } of matchScenes) {
    test(`外部匹配 · ${name} @${width}px`, async ({ page, backend }) => {
      await page.setViewportSize({ width, height: 900 });
      const mock = await backend.start({ signedInAs: "curator" });
      seedMatches(mock.curation, mock);
      await page.goto(path);
      await expect(heading(page, "外部匹配")).toBeVisible();
      await expect(matchesTabs(page).getByRole("link", { name: `${name}，${count} 张` })).toHaveAttribute("aria-current", "page");
      await expect(ready(page)).toBeVisible();
      await checkLayout(page, `外部匹配 · ${name} @${width}px`);
      if (name === "模型修正") {
        await correctionToggle(page).click();
        await expect(page.getByRole("button", { name: "专辑艺人的出处" })).toBeVisible();
        await checkLayout(page, `外部匹配 · 展开模型修正 @${width}px`);
      }
    });
  }

  test(`外部匹配 · 冲突详情 @${width}px`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    const mock = await backend.start({ signedInAs: "curator" });
    const { first } = seedMatches(mock.curation, mock);
    await page.goto(`/matches?release=${first.release_id}`);
    await expect(localDetail(page).getByRole("button", { name: candidateGood })).toBeVisible();
    if (width === 1440) {
      const list = queue(page);
      await expect(list).toBeVisible();
      const [left, right] = await Promise.all([list.boundingBox(), localDetail(page).boundingBox()]);
      expect(left?.x ?? Infinity).toBeLessThan(right?.x ?? 0);
      expect((left?.y ?? 0) + (left?.height ?? 0)).toBeGreaterThan(right?.y ?? Infinity);
      await expect(page.getByRole("link", { name: "返回列表" })).toHaveCount(0);
    } else {
      await expect(queue(page)).toHaveCount(0);
      await expect(page.getByRole("link", { name: "返回列表" })).toHaveAttribute("href", "/matches");
    }
    await checkLayout(page, `冲突详情 @${width}px`);
  });

  for (const { name, path, ready } of libraryScenes) {
    test(`曲库 · ${name} @${width}px`, async ({ page, backend }) => {
      await page.setViewportSize({ width, height: 900 });
      const mock = await backend.start({ signedInAs: "curator" });
      seedMatches(mock.curation, mock);
      mock.seedHistory(3);
      await page.goto(path);
      await expect(heading(page, "曲库")).toBeVisible();
      await expect(libraryTabs(page).getByRole("link", { name, exact: true })).toHaveAttribute("aria-current", "page");
      await expect(ready(page)).toBeVisible();
      const flow = page.getByRole("list", { name: "曲库的处理流程" });
      const links = flow.getByRole("link");
      await expect(links).toHaveCount(5);
      for (const [index, step] of ["目录", "扫描", "识别", "补全", "等你决定"].entries()) {
        await expect(links.nth(index)).toHaveAccessibleName(new RegExp(`^${step}：(?!读取中$).+`));
      }
      await expect(flow.getByRole("link", { name: "等你决定：7 张有冲突，2 张放宽匹配" })).toHaveAttribute("href", "/matches");
      await expect(flow.getByRole("link", { name: /^识别：/ })).toHaveAttribute("href", "/settings/library?tab=curation");
      await checkLayout(page, `曲库 · ${name} @${width}px`);
    });
  }
}

test("外部匹配选版成功后保留已处理行，收起其他候选并可去下一项", async ({ page, backend }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const mock = await backend.start({ signedInAs: "curator" });
  const { first, next, matching } = seedMatches(mock.curation, mock);
  await page.goto("/matches");
  await queue(page).getByRole("link", { name: /^潮线以北，纸屿/ }).click();
  await expect(page).toHaveURL(new RegExp(`release=${first.release_id}$`));
  const detail = localDetail(page);
  await detail.getByRole("button", { name: candidateGood }).click();
  const notice = page.getByRole("region", { name: "提示" });
  await expect(notice.getByText(/已选这一版，封面/)).toBeVisible();
  await expect(queue(page).getByRole("listitem").first().getByRole("link", { name: "潮线以北，纸屿，已处理" })).toBeVisible();
  await expect(notice.getByRole("link", { name: "在操作记录里查看" })).toHaveAttribute("href", `/settings/operations?release=${first.release_id}`);
  await expect(detail.getByRole("button", { name: candidateMismatch })).toHaveCount(0);
  await detail.getByRole("button", { name: "其余 4 个候选已收起" }).click();
  await expect(detail.getByRole("button", { name: candidateMismatch })).toBeDisabled();
  const requests = mock.callsTo("POST", selectionPath(first.release_id));
  expect(requests.map(({ body }) => body)).toEqual([{ source: first.source, snapshot_id: first.snapshot_id, external_id: matching.external_id }]);
  await notice.getByRole("button", { name: "下一项" }).click();
  await expect(page).toHaveURL(new RegExp(`release=${next.release_id}$`));
});

test("外部匹配窄屏选到已变化的候选时提示刷新，保留候选并可返回队列", async ({ page, backend }) => {
  await page.setViewportSize({ width: 800, height: 900 });
  const mock = await backend.start({ signedInAs: "curator" });
  const { first, mismatch } = seedMatches(mock.curation, mock);
  await page.route(`**${selectionPath(first.release_id)}`, async (route) => {
    expect(route.request().postDataJSON()).toEqual({ source: first.source, snapshot_id: first.snapshot_id, external_id: mismatch.external_id });
    await route.fulfill({ status: 409, json: { error: { code: "item_stale", message: "候选已经变了" }, request_id: "test-conflict" } });
  });
  await page.goto("/matches");
  await queue(page).getByRole("link", { name: /^潮线以北，纸屿/ }).click();
  await expect(queue(page)).toHaveCount(0);
  const detail = localDetail(page);
  await expect(detail.getByText("1998")).toBeVisible();
  const pick = detail.getByRole("button", { name: candidateMismatch });
  await pick.click();
  const error = page.getByRole("region", { name: "提示" }).getByRole("alert");
  await expect(error).toContainText("候选已经变了，页面刷新后请再看一下。");
  await expect(pick).toBeEnabled();
  await page.getByRole("link", { name: "返回列表" }).click();
  await expect(localDetail(page)).toHaveCount(0);
  await expect(queue(page).getByRole("link", { name: /^潮线以北，纸屿/ })).toBeVisible();
  expect(mock.curation.conflicts).toHaveLength(2);
});

test("外部匹配的出处浮层可用键盘打开，Esc 后焦点回到按钮", async ({ page, backend }) => {
  await page.setViewportSize({ width: 375, height: 900 });
  const mock = await backend.start({ signedInAs: "curator" });
  seedMatches(mock.curation, mock);
  await page.goto("/matches?tab=corrections");
  const toggle = correctionToggle(page);
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  await toggle.focus();
  await page.keyboard.press("Enter");
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  const trigger = page.getByRole("button", { name: "专辑艺人的出处" });
  await trigger.focus();
  await page.keyboard.press("Enter");
  const popover = page.getByRole("dialog", { name: "专辑艺人的出处" });
  await expect(popover.getByText("合成歌手/潮间带/01.flac")).toBeVisible();
  await expect(popover.locator("mark")).toHaveText("合成歌手");
  await expectNoHorizontalOverflow(page, "模型修正出处浮层 @375px");
  await expectNoSeriousViolations(page, "模型修正出处浮层 @375px");
  await page.keyboard.press("Escape");
  await expect(popover).toHaveCount(0);
  await expect(trigger).toBeFocused();
  await expect(trigger).toHaveAttribute("aria-expanded", "false");
});

test("曲库流程链接可切换标签和页面，运行中的扫描在流程条显示进度", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  seedMatches(mock.curation, mock);
  mock.scanFinishesAfterReads = null;
  const { progress, root_progress } = decodeScan(sampleBody("scan-feedback/second-root-reading"));
  if (progress == null || root_progress == null) throw new Error("缺少第二个目录的扫描进度样本");
  mock.seedScan({ progress, root_progress }, true);
  await page.goto("/settings/library?tab=records");
  const flow = page.getByRole("list", { name: "曲库的处理流程" });
  const scan = flow.getByRole("link", { name: "扫描：正在扫描 49%" });
  await expect(scan).toBeVisible();
  await expect(scan.locator("..")).toHaveAttribute("data-tone", "active");
  await scan.click();
  await expect(libraryTabs(page).getByRole("link", { name: "目录与扫描" })).toHaveAttribute("aria-current", "page");
  await flow.getByRole("link", { name: /^识别：/ }).click();
  await expect(libraryTabs(page).getByRole("link", { name: "自动整理" })).toHaveAttribute("aria-current", "page");
  await flow.getByRole("link", { name: /^等你决定：/ }).click();
  await expect(heading(page, "外部匹配")).toBeVisible();
});
