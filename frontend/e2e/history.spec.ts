import { installZoneAudio } from "./support/zones";
import type { ApiMock } from "./support/api-mock";
import AxeBuilder from "@axe-core/playwright";
import type { Locator, Page } from "@playwright/test";
import { historyItem, historyPage, historyQueue } from "../src/test/history-data";
import type { HistoryItemDTO } from "../src/features/listening/api/decoders";
import { LONG_ARTIST, LONG_TITLE } from "./support/albums-data";
import { expectMinimumFontSize, expectNoDocumentScroll, expectNoHorizontalOverflow, expectVisibleFocusRing, widths } from "./support/checks";
import { expect, test } from "./support/fixtures";

const plays = "/api/v1/me/plays";
const table = (page: Page) => page.getByRole("table", { name: "播放历史" });
const row = (page: Page, title: string) => table(page).getByRole("row").filter({ has: page.getByText(title, { exact: true }) });

/** 后注册的页面路由只接管历史与音频；会话、外壳等继续使用已有受控后端。 */
async function mockHistory(page: Page, mock: ApiMock, items = [historyItem(1), historyItem(2, { present: false })]) {
  mock.zones.register(items);
  const state = { items: [...items], deletes: [] as string[] };
  await page.route("**/api/v1/me/plays**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    if (request.method() === "DELETE") {
      state.deletes.push(url.pathname);
      const target = url.pathname.startsWith(`${plays}/tracks/`) ? url.pathname.split("/").at(-1) : undefined;
      const removed = state.items.filter((item) => target === undefined || item.track_id === target);
      state.items = state.items.filter((item) => !removed.includes(item));
      await route.fulfill({ json: { deleted: removed.reduce((sum, item) => sum + item.play_count, 0) } });
    } else if (url.pathname === `${plays}/tracks`) {
      await route.fulfill({ json: historyPage(state.items, Number(url.searchParams.get("page") ?? 1), Number(url.searchParams.get("page_size") ?? 50)) });
    } else if (url.pathname === `${plays}/queue`) {
      await route.fulfill({ json: historyQueue(state.items) });
    } else if (url.pathname === `${plays}/recent-releases`) {
      await route.fulfill({ json: { has_history: state.items.length > 0, items: state.items.filter((item) => item.present).slice(0, 8).map((item) => ({ group_id: item.group_id, release: item.release, last_track: { id: item.track_id, title: item.title }, last_played_at: item.last_played_at })) } });
    } else {
      await route.fallback();
    }
  });
  await installZoneAudio(page);
  return state;
}

async function axe(page: Page, label: string) {
  const { violations } = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
  expect(violations.map((violation) => ({ id: violation.id, targets: violation.nodes.map((node) => node.target) })), label).toEqual([]);
}

async function keyboardActivate(page: Page, target: Locator) {
  for (let index = 0; index < 120; index += 1) {
    if (await target.evaluate((element) => element === document.activeElement)) {
      await expectVisibleFocusRing(page, "历史页键盘操作");
      await page.keyboard.press("Enter");
      return;
    }
    await page.keyboard.press("Tab");
  }
  throw new Error("Tab 无法抵达历史页控件");
}

for (const width of widths) {
  test(`${width}px：历史长内容、缺失行、移除与清除对话框不溢出，axe 无违规`, async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const long = historyItem(1, { title: LONG_TITLE, artist: LONG_ARTIST });
    long.release = { ...long.release, title: LONG_TITLE };
    const missing = historyItem(2, { present: false });
    await mockHistory(page, mock, [long, missing]);
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/me/history");
    await expect(table(page)).toBeVisible();
    await expect(row(page, long.title).getByRole("button", { name: `播放 ${long.title}`, exact: true })).toBeEnabled();
    await expect(row(page, missing.title).getByText("文件缺失", { exact: true })).toBeVisible();
    await expect(row(page, missing.title).getByRole("link")).toHaveCount(0);
    // 窄屏（小于 768px）心形收进“更多”，在下面打开菜单时检查“收藏”；宽屏是行内心形（未收藏、平时不显示，悬停所在行才出现）。
    if (width >= 768) {
      for (const item of [long, missing]) {
        const heart = row(page, item.title).getByRole("button", { name: `收藏《${item.title}》`, exact: true });
        await expect(heart).toBeEnabled();
        await expect(heart).toHaveAttribute("aria-pressed", "false");
      }
    } else {
      await expect(row(page, long.title).getByRole("button", { name: `收藏《${long.title}》`, exact: true })).toHaveCount(0);
    }
    const muted = await row(page, missing.title).getByText(missing.title, { exact: true }).evaluate((element) => ({ color: getComputedStyle(element).color, secondary: getComputedStyle(document.documentElement).getPropertyValue("--text-secondary").trim() }));
    const secondaryColor = await page.evaluate((value) => { const element = document.createElement("span"); element.style.color = value; document.body.append(element); const color = getComputedStyle(element).color; element.remove(); return color; }, muted.secondary);
    expect(muted.color).toBe(secondaryColor);
    await expectNoHorizontalOverflow(page, "历史页");
    await expectNoDocumentScroll(page, "历史页");
    await expectMinimumFontSize(page, "历史页");
    await axe(page, "历史页");

    const more = row(page, missing.title).getByRole("button", { name: "更多操作" });
    // 长表格先滚到操作区，等浏览器交付滚动事件后再点击，避免自动定位的旧 scroll 事件关闭刚打开的菜单。
    await more.evaluate((element) => element.scrollIntoView({ block: "center" }));
    await page.evaluate(() => new Promise<void>((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));
    await expect(more).toBeEnabled();
    // 精确指针下行内动作平时不接收指针（pointer-events: none），鼠标先移到这一行上才能点到。
    await row(page, missing.title).hover();
    await more.click();
    await expect(page.getByRole("menuitem", { name: "添加到歌单…" })).toBeEnabled();
    if (width < 768) await expect(page.getByRole("menuitem", { name: "收藏", exact: true })).toBeEnabled();
    await expect(page.getByRole("menuitem", { name: "下一首播放" })).toBeDisabled();
    await expect(page.getByRole("menuitem", { name: "加入队列" })).toBeDisabled();
    await page.getByRole("menuitem", { name: "从历史中移除" }).click();
    let dialog = page.getByRole("dialog", { name: "从播放历史中移除此曲目？" });
    await expect(dialog).toBeVisible();
    await expectNoHorizontalOverflow(page, "移除确认");
    await axe(page, "移除确认");
    await dialog.getByRole("button", { name: "取消" }).click();
    // 清除全部历史在页头的“···”（历史操作）里。
    await page.getByRole("button", { name: "历史操作", exact: true }).click();
    await page.getByRole("menuitem", { name: "清除全部历史" }).click();
    dialog = page.getByRole("dialog", { name: "清除播放历史？" });
    await expect(dialog).toBeVisible();
    await expectNoHorizontalOverflow(page, "清除确认");
    await axe(page, "清除确认");
    await page.keyboard.press("Escape");
    await expect(dialog).not.toBeVisible();
  });
}

test("纯键盘：侧栏进入播放历史，行内播放，更多→移除→确认，清除全部→确认", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "listener" });
  const first = historyItem(1);
  const second = historyItem(2);
  const state = await mockHistory(page, mock, [first, second]);
  await page.goto("/");
  await expect(page.getByRole("heading", { level: 1, name: "概览" })).toBeVisible();
  await keyboardActivate(page, page.getByRole("navigation", { name: "主导航" }).getByRole("link", { name: "播放历史", exact: true }));
  await expect(page).toHaveURL(/\/me\/history$/);
  await expect(table(page)).toBeVisible();
  const play = row(page, first.title).getByRole("button", { name: `播放 ${first.title}`, exact: true });
  await expect(play).toBeEnabled();
  await keyboardActivate(page, play);
  const bar = page.getByRole("region", { name: "播放器", exact: true });
  // 状态文字只在加载、缓冲时出现：开始播放后主按钮变成“暂停”，“正在加载”消失。
  await expect(bar.getByRole("button", { name: "暂停", exact: true })).toBeVisible();
  await expect(bar.getByText("正在加载", { exact: true })).toHaveCount(0);
  await expect(bar).toContainText(first.title);
  await keyboardActivate(page, row(page, first.title).getByRole("button", { name: "更多操作" }));
  await expect(page.getByRole("menuitem", { name: "添加到歌单…" })).toBeEnabled();
  await page.keyboard.press("End");
  await expect(page.getByRole("menuitem", { name: "从历史中移除" })).toBeFocused();
  await page.keyboard.press("Enter");
  let dialog = page.getByRole("dialog", { name: "从播放历史中移除此曲目？" });
  await expect(dialog.getByRole("button", { name: "取消" })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(dialog.getByRole("button", { name: "从历史中移除" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(row(page, first.title)).toHaveCount(0);
  expect(state.deletes).toEqual([`${plays}/tracks/${first.track_id}`]);
  await expect(page.getByRole("heading", { name: /^歌曲/ })).toBeFocused();
  await keyboardActivate(page, page.getByRole("button", { name: "历史操作", exact: true }));
  await expect(page.getByRole("menuitem", { name: "清除全部历史" })).toBeFocused();
  await page.keyboard.press("Enter");
  dialog = page.getByRole("dialog", { name: "清除播放历史？" });
  await expect(dialog.getByRole("button", { name: "取消" })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(dialog.getByRole("button", { name: "清除播放历史" })).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByText("已清除你的播放历史")).toBeVisible();
  await expect(table(page)).toHaveCount(0);
  // “歌曲 N”随清空消失，焦点落到页头的标题。
  await expect(page.getByRole("heading", { level: 1, name: "播放历史" })).toBeFocused();
  expect(state.deletes).toEqual([`${plays}/tracks/${first.track_id}`, plays]);
});

test("概览全部历史链接直达历史页，/me 是“我的”页，地址恢复分页", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "listener" });
  const items: HistoryItemDTO[] = Array.from({ length: 51 }, (_, index) => historyItem(index + 1));
  await mockHistory(page, mock, items);
  await page.goto("/");
  const allHistory = page.getByRole("region", { name: "最近播放", exact: true }).getByRole("link", { name: "全部历史" });
  await expect(allHistory).toHaveAttribute("href", "/me/history");
  await allHistory.click();
  await expect(page).toHaveURL(/\/me\/history$/);
  await expect(table(page)).toBeVisible();
  const pagination = page.getByRole("navigation", { name: "播放历史分页" });
  const current = pagination.locator('[aria-current="page"]');
  await expect(current).toContainText("第 1 / 2 页");
  await pagination.getByRole("link", { name: "第 2 页" }).click();
  await expect(page).toHaveURL(/\/me\/history\?page=2$/);
  await expect(current).toContainText("第 2 / 2 页");
  // /me 是“我的”页（窄屏标签栏的“我的”），不再转到“我喜欢的音乐”。
  await page.goto("/me");
  await expect(page).toHaveURL(/\/me$/);
  await expect(page.getByRole("heading", { level: 1, name: "我的", exact: true })).toBeVisible();
  await page.goto("/me/liked");
  const nav = page.getByRole("navigation", { name: "主导航", exact: true });
  await expect(nav.getByRole("link", { name: "我喜欢的音乐", exact: true })).toHaveAttribute("aria-current", "page");
  await expect(page.getByRole("navigation", { name: "我的音乐", exact: true })).toHaveCount(0);
  await page.goto("/me/history?page=2");
  await expect(row(page, "历史曲目 51")).toBeVisible();
  await expect(row(page, "历史曲目 1")).toHaveCount(0);
  await page.reload();
  await expect(row(page, "历史曲目 51")).toBeVisible();
  await expect(current).toContainText("第 2 / 2 页");
  await page.goto("/me/history?page=9");
  await expect(page.getByText(/此页没有记录。/)).toBeVisible();
  await expect(page).toHaveURL(/\?page=9$/);
  await page.getByRole("link", { name: "返回第一页" }).click();
  await expect(row(page, "历史曲目 1")).toBeVisible();
});
