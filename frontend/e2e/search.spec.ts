import AxeBuilder from "@axe-core/playwright";
import type { Locator, Page } from "@playwright/test";
import { albumGroup } from "../src/test/catalog-data";
import { searchAlbumPage, searchRequestKey } from "../src/test/search-data";
import { expect, test } from "./support/fixtures";
import { expectNoDocumentScroll, expectNoHorizontalOverflow, expectVisibleFocusRing } from "./support/checks";
import { installSearchPlayback, seedSearch } from "./support/search";
import { mediaState, observeMedia } from "./real/support";
import { queueSnapshotStep4 } from "./support/search-step4";
import { seedArtistsE2E } from "./support/artist-seed";

const visibleSearch = (page: Page) => page.locator('input[data-global-search]:visible');

async function expectAxeClean(page: Page) {
  const { violations } = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"]).analyze();
  expect(violations.map(({ id, nodes }) => ({ id, targets: nodes.map((node) => node.target) }))).toEqual([]);
}

async function textLines(element: Locator) {
  return element.evaluate((node) => {
    const tops = new Set<number>();
    const walker = document.createTreeWalker(node, NodeFilter.SHOW_TEXT);
    for (let text = walker.nextNode(); text !== null; text = walker.nextNode()) {
      if (!text.textContent?.trim()) continue;
      const range = document.createRange();
      range.selectNodeContents(text);
      for (const rect of range.getClientRects()) if (rect.width > 0 && rect.height > 0) tops.add(Math.round(rect.top));
    }
    return tops.size;
  });
}

async function tabTo(page: Page, target: Locator) {
  for (let i = 0; i < 100; i += 1) {
    if (await target.evaluate((element) => element === document.activeElement)) return;
    await page.keyboard.press("Tab");
  }
  throw new Error("纯键盘无法到达播放按钮");
}

const layouts = [
  ...[320, 375, 390, 768, 1024, 1440].map((width) => ({ width, colorScheme: "light" as const })),
  ...[390, 1440].map((width) => ({ width, colorScheme: "dark" as const })),
];

for (const { width, colorScheme } of layouts) {
  test(`${width}px ${colorScheme}：搜索框、长建议与总览无溢出且 axe 无违规`, async ({ page, backend }, info) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ colorScheme, reducedMotion: "reduce" });
    const mock = await backend.start({ signedInAs: "listener" });
    const { album, track } = seedSearch(mock, true);
    expect(track.artist_refs?.map((ref) => ref.name).join(" / "), "长曲目署名与艺人引用必须一致").toBe(track.artist);
    expect(album.group.representative.artist_refs?.map((ref) => ref.name).join(" / "), "长专辑署名与艺人引用必须一致").toBe(album.group.representative.artist);
    await page.goto("/albums");
    await expect(page.getByRole("heading", { name: "专辑", exact: true })).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("data-theme", colorScheme);
    if (width === 1440) await expect(visibleSearch(page)).toHaveCSS("width", "360px");
    await page.keyboard.press("/");
    const input = visibleSearch(page);
    await expect(input).toBeFocused();
    await page.evaluate(() => document.fonts.ready.then(() => undefined));
    if (width >= 768) {
      const rect = await input.boundingBox();
      expect(rect).not.toBeNull();
      expect(rect?.x).toBeGreaterThanOrEqual(0);
      expect(rect?.width).toBeLessThanOrEqual(520);
      if (width === 1440) expect(rect?.width).toBe(520);
      expect((rect?.x ?? 0) + (rect?.width ?? 0)).toBeLessThanOrEqual(width);
    } else {
      await expect(page.getByRole("dialog", { name: "搜索全部音乐" })).toBeVisible();
      expect(await page.getByRole("dialog").evaluate((node) => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(0);
    }
    await input.fill("爱");
    const popup = page.getByRole("listbox", { name: "搜索建议", exact: true });
    await expect(popup.getByRole("option")).toHaveCount(3);
    const rect = await popup.boundingBox();
    expect(rect?.x).toBeGreaterThanOrEqual(0);
    expect((rect?.x ?? 0) + (rect?.width ?? 0)).toBeLessThanOrEqual(width);
    if (width === 1440) expect(rect?.width).toBeCloseTo(518, 0);
    expect(rect?.y).toBeGreaterThan((await input.boundingBox())?.y ?? 0);
    expect(await popup.evaluate((node) => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(0);
    const fullTexts = [
      ["专辑", [album.group.representative.album_title, album.group.representative.artist, `作曲：${album.match.original}`]],
      ["曲目", [track.title, `${track.artist} · ${track.release.album_title}`, `厂牌：${track.match.original}`]],
    ] as const;
    for (const [group, texts] of fullTexts) {
      const option = popup.getByRole("group", { name: group, exact: true }).getByRole("option");
      for (const expected of texts) {
        const line = option.getByText(expected.replace(/\s+/g, " ").trim(), { exact: true });
        await expect(line).toHaveCSS("white-space", "nowrap");
        await expect(line).toHaveCSS("text-overflow", "ellipsis");
        await expect(line).toHaveCSS("overflow", "hidden");
        expect(await textLines(line)).toBe(1);
        expect(await line.evaluate((node) => node.scrollWidth > node.clientWidth), "长文字应实际截断").toBe(true);
      }
      // 行尾还有版本数或时长，读屏名仍必须包含三行完整原文。
      const fullText = texts.join(" ").replace(/\s+/g, " ").trim();
      const prefix = new RegExp(`^${fullText.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}(?:\\s|$)`);
      await expect(option).toHaveAccessibleName(prefix);
    }
    if (width >= 768) expect(rect?.height).toBeLessThanOrEqual(320);
    expect((rect?.y ?? 0) + (rect?.height ?? 0)).toBeLessThanOrEqual(900);
    const first = await popup.getByRole("option").nth(0).boundingBox();
    const second = await popup.getByRole("option").nth(1).boundingBox();
    expect(second?.y).toBeGreaterThanOrEqual((first?.y ?? 0) + (first?.height ?? 0));
    await expectNoHorizontalOverflow(page, "建议浮层");
    if (width === 1440 || width === 390) await page.screenshot({ path: info.outputPath(`search-${width}-${colorScheme}-suggestions.png`), fullPage: true });
    await expectAxeClean(page);
    await input.press("Enter");
    await expect(page).toHaveURL(/\/search\?q=/);
    await expect(page.getByRole("table", { name: "曲目结果" })).toBeVisible();
    // 专辑与曲目有结果时，没有结果的艺人一栏不出现（不留一块只写“没有找到”的区块）。
    await expect(page.getByRole("heading", { name: "艺人", exact: true })).toHaveCount(0);
    const categories = page.getByRole("navigation", { name: "结果类别" });
    const empty = categories.getByRole("link", { name: "艺人，0 位" });
    await expect(empty).toBeDisabled();
    await expect(empty).not.toHaveAttribute("href");
    await expect(page.getByText("没有找到匹配的艺人。", { exact: true })).toHaveCount(0);
    await expect(page.getByRole("alert")).toHaveCount(0);
    const albums = page.getByRole("heading", { name: "专辑", exact: true });
    const tracks = page.getByRole("heading", { name: "曲目", exact: true });
    const albumBox = await albums.boundingBox();
    const trackBox = await tracks.boundingBox();
    expect(albumBox).not.toBeNull();
    expect(trackBox).not.toBeNull();
    expect(albumBox?.y).toBeGreaterThan((trackBox?.y ?? 0) + (trackBox?.height ?? 0));
    // 宽表单行省略，窄容器标题可换行；省略后仍提供完整的悬停文字与可访问名称。
    const table = page.getByRole("table", { name: "曲目结果" });
    const stacked = await table.evaluate((node) => node.clientWidth < 640);
    const artist = table.getByRole("link", { name: track.artist, exact: true });
    await expect(artist).toBeVisible();
    await expect(artist).toHaveAccessibleName(track.artist);
    for (const text of [track.title, track.artist, track.release.album_title]) {
      const content = table.getByTitle(text, { exact: true });
      await expect(content).toContainText(text);
      await expect(content).toHaveAttribute("title", text);
      if (!stacked) {
        await expect(content).toHaveCSS("white-space", "nowrap");
        await expect(content).toHaveCSS("text-overflow", "ellipsis");
      }
    }
    await expect(table.getByRole("rowheader", { name: track.title })).toBeVisible();
    await expect(table.getByText(`厂牌：${track.match.original}`, { exact: true })).toHaveText(`厂牌：${track.match.original}`);
    expect(await textLines(artist), "艺人栏目在宽表与窄容器中均保持单行").toBe(1);
    if (stacked) expect(await textLines(table.getByText(track.title, { exact: true })), "窄容器的长标题可换行").toBeGreaterThan(1);
    const action = table.getByRole("button", { name: /^播放 / });
    await expect(action).toHaveAccessibleName(/^播放 /);
    expect(await action.evaluate((node) => node.scrollWidth <= node.clientWidth)).toBe(true);
    await expectNoHorizontalOverflow(page, "总览结果");
    await expectNoDocumentScroll(page, "总览结果");
    if (width === 1440 || width === 390) await page.screenshot({ path: info.outputPath(`search-${width}-${colorScheme}-results.png`), fullPage: true });
    await expectAxeClean(page);
    // 时长是一个数值，不应被长标题或专辑名挤成“3:0 / 4”。保留截图复核发现的产品回归。
    const duration = page.getByRole("table", { name: "曲目结果" }).getByText("3:04", { exact: true });
    await expect(duration).toBeVisible();
    expect.soft(await textLines(duration), "曲目时长保持一行").toBe(1);
    if (width < 768) {
      await page.locator("#main").focus();
      await page.keyboard.press("/");
      await expect(page.locator('#main input[data-global-search]')).toBeFocused();
      await expect(page.getByRole("dialog")).toHaveCount(0);
    }
  });
}

for (const width of [1440, 390]) {
  test(`${width}px：纯键盘搜索并播放`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    const mock = await backend.start({ signedInAs: "listener" });
    const { track } = seedSearch(mock);
    await installSearchPlayback(page);
    await observeMedia(page);
    await page.goto("/albums");
    await expect(page.getByRole("heading", { name: "专辑", exact: true })).toBeVisible();
    await page.keyboard.press("/");
    await expect(visibleSearch(page)).toBeFocused();
    await page.keyboard.type("爱");
    const popup = page.getByRole("listbox", { name: "搜索建议", exact: true });
    await expect(popup.getByRole("option")).toHaveCount(3);
    await page.keyboard.press("ArrowUp");
    await expect(popup.getByRole("option", { name: /全部结果/ })).toHaveAttribute("aria-selected", "true");
    await page.keyboard.press("Enter");
    const play = page.getByRole("button", { name: /^播放 / });
    await expect(play).toBeEnabled();
    await tabTo(page, play);
    await expectVisibleFocusRing(page, "搜索播放按钮");
    await page.keyboard.press("Enter");
    await expect.poll(() => page.evaluate(() => window.playbackTestEvents.some((event) => event.type === "playing" && event.src.includes("/streams/")))).toBe(true);
    expect((await mediaState(page))?.src).toContain("/streams/");
    expect(mock.zones.currentTrack()).toBe(track.track_id);
    await expect(page.getByRole("region", { name: "播放器", exact: true })).toContainText(track.title);
  });
}

test("选择曲目建议只打开所在专辑，不直接播放", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "listener" });
  const { track } = seedSearch(mock);
  await page.goto("/albums");
  const queueBefore = await queueSnapshotStep4(mock);
  await visibleSearch(page).fill("爱");
  const popup = page.getByRole("listbox", { name: "搜索建议", exact: true });
  await expect(popup.getByRole("option")).toHaveCount(3);
  await visibleSearch(page).press("ArrowDown");
  await visibleSearch(page).press("ArrowDown");
  await visibleSearch(page).press("Enter");
  await expect(page).toHaveURL((url) => url.pathname === `/albums/${track.group_id}` && url.searchParams.get("release") === track.release.id && url.searchParams.get("track") === track.track_id);
  await expect(page.getByRole("heading", { name: track.release.album_title, exact: true, level: 1 })).toBeVisible();
  await expect(page.getByRole("button", { name: "播放整张专辑", exact: true })).toBeEnabled();
  await expect(page.getByRole("region", { name: "播放器", exact: true })).toHaveCount(0);
  expect(mock.callsTo("POST", /\/commands$/).filter((call) => typeof call.body === "object" && call.body !== null && "command" in call.body && ["play_tracks", "play", "play_entry", "next", "previous"].includes(String(call.body.command)))).toHaveLength(0);
  expect(await queueSnapshotStep4(mock)).toEqual(queueBefore);
});

test("Shift+Enter 直接播放选中建议，保留浮层并记录最近搜索", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "listener" });
  const { track } = seedSearch(mock);
  await installSearchPlayback(page);
  await observeMedia(page);
  await page.goto("/albums");
  const input = visibleSearch(page);
  await input.fill("爱");
  const popup = page.getByRole("listbox", { name: "搜索建议" });
  const option = popup.getByRole("group", { name: "曲目" }).getByRole("option");
  await expect(option).toBeVisible();
  await input.press("ArrowDown");
  await input.press("ArrowDown");
  await expect(option).toHaveAttribute("aria-selected", "true");
  await input.press("Shift+Enter");
  await expect(page.getByText(`正在播放《${track.title}》`, { exact: true })).toBeVisible();
  await expect.poll(() => mock.zones.currentTrack()).toBe(track.track_id);
  await expect.poll(() => page.evaluate(() => window.playbackTestEvents.some((event) => event.type === "playing" && event.src.includes("/streams/")))).toBe(true);
  await expect(option).toBeVisible();
  await expect(option).toHaveAttribute("data-current", "");
  await expect(input).toBeFocused();
  await expect(page).toHaveURL(/\/albums$/);
  await input.press("Escape");
  await expect(popup).toBeHidden();
  await input.press("Escape");
  await expect(input).toHaveValue("");
  await page.getByRole("heading", { name: "专辑", exact: true }).click();
  await input.focus();
  const recent = page.getByRole("listbox", { name: "最近搜索" });
  await expect(recent.getByRole("option", { name: "爱", exact: true })).toBeVisible();
  await input.press("ArrowDown");
  await input.press("Delete");
  await expect(recent).toBeHidden();
  await page.goto("/search");
  await expect(visibleSearch(page)).toHaveCount(1);
  await expect(page.getByText("输入艺人、专辑或曲目名称开始搜索。")).toBeVisible();
});

test("点击窄屏曲目建议的播放键，整屏搜索层保持打开", async ({ page, backend }) => {
  await page.setViewportSize({ width: 390, height: 900 });
  const mock = await backend.start({ signedInAs: "listener" });
  const { track } = seedSearch(mock);
  await installSearchPlayback(page);
  await page.goto("/albums");
  await page.getByRole("button", { name: "搜索全部音乐" }).click();
  const sheet = page.getByRole("dialog", { name: "搜索全部音乐" });
  await sheet.getByRole("combobox").fill("爱");
  const play = sheet.getByTitle(`播放 ${track.title}`, { exact: true });
  await expect(play).toBeVisible();
  await play.click();
  await expect.poll(() => mock.zones.currentTrack()).toBe(track.track_id);
  await expect(sheet).toBeVisible();
  await expect(page).toHaveURL(/\/albums$/);
  const toast = page.getByText(`正在播放《${track.title}》`, { exact: true });
  await expect(toast).toBeVisible();
  await expect(page.locator('section[aria-label="提示"]:popover-open').filter({ has: toast })).toHaveCount(1);
  await page.keyboard.press("Escape");
  await expect(sheet).toBeHidden();
});

test("滚动建议时全部结果入口固定在浮层底部", async ({ page, backend }) => {
  await page.setViewportSize({ width: 1440, height: 360 });
  const mock = await backend.start({ signedInAs: "listener" });
  const { album, track, suggestions } = seedSearch(mock);
  suggestions.albums.items = Array.from({ length: 4 }, (_, index) => {
    const group = albumGroup(350 + index, { title: `爱之建议专辑 ${index + 1}` });
    return { ...album, group, matched_release_id: group.representative.id };
  });
  suggestions.tracks.items = Array.from({ length: 4 }, (_, index) => {
    const id = `00000000-0000-4000-8000-00000000010${index}`;
    return { ...track, track_id: id, title: `爱之建议曲目 ${index + 1}`, match: { ...track.match, track_id: id } };
  });
  await page.goto("/albums");
  await visibleSearch(page).fill("爱");
  const popup = page.getByRole("listbox", { name: "搜索建议" });
  const all = popup.getByRole("option", { name: "查看“爱”的全部结果" });
  const firstAlbum = popup.getByRole("group", { name: "专辑" }).getByRole("option").first();
  const lastTrack = popup.getByRole("group", { name: "曲目" }).getByRole("option").last();
  await expect(firstAlbum).toBeInViewport({ ratio: 1 });
  await expect(lastTrack).not.toBeInViewport();
  await expect(all).toBeInViewport({ ratio: 1 });
  const before = await all.boundingBox();
  await firstAlbum.hover();
  await page.mouse.wheel(0, 420);
  await expect(lastTrack).toBeInViewport({ ratio: 1 });
  await expect(firstAlbum).not.toBeInViewport();
  await expect(all).toBeInViewport({ ratio: 1 });
  expect((await all.boundingBox())?.y).toBe(before?.y);
});

test("类别切换与分页写进地址，刷新和历史导航保持结果", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "listener" });
  const { album } = seedSearch(mock);
  const items = Array.from({ length: 25 }, (_, i) => {
    const group = albumGroup(300 + i, { title: `爱之合成专辑 ${i + 1}` });
    return { ...album, group, matched_release_id: group.representative.id };
  });
  for (const [pageNumber, pageSize] of [[1, 10], [1, 24], [2, 24]] as const) {
    const params = new URLSearchParams({ q: "爱", type: "albums", page: String(pageNumber), page_size: String(pageSize) });
    mock.search.responses.set(searchRequestKey("/api/v1/search", params), {
      status: 200,
      body: searchAlbumPage({
        items: items.slice((pageNumber - 1) * pageSize, pageNumber * pageSize),
        pagination: { page: pageNumber, page_size: pageSize, total: items.length, has_more: pageNumber * pageSize < items.length },
      }),
    });
  }
  await page.goto("/search?q=爱");
  await page.getByRole("link", { name: "全部 25 张" }).click();
  await expect(page).toHaveURL((url) => url.searchParams.get("type") === "albums" && !url.searchParams.has("page"));
  const tab = page.getByRole("navigation", { name: "结果类别" }).getByRole("link", { name: "专辑，25 张" });
  const pager = page.getByRole("navigation", { name: "专辑结果分页" });
  await pager.getByRole("link", { name: "下一页" }).click();
  await expect(page).toHaveURL((url) => url.searchParams.get("type") === "albums" && url.searchParams.get("page") === "2");
  await page.reload();
  await expect(tab).toHaveAttribute("aria-current", "page");
  await expect(pager.locator('[aria-current="page"]')).toContainText("第 2 页");
  await expect(page.getByRole("link", { name: /^爱之合成专辑 25\s/ })).toBeVisible();
  await page.goBack();
  await expect(pager.locator('[aria-current="page"]')).toContainText("第 1 页");
  await page.goForward();
  await expect(pager.locator('[aria-current="page"]')).toContainText("第 2 页");
});

for (const width of [320, 375, 1024, 1440]) {
  test(`${width}px 搜索艺人书架：别名匹配显示艺人概况且不溢出`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    const mock = await backend.start({ signedInAs: "listener" });
    const seed = seedArtistsE2E(mock, { merged: true });
    await page.goto(`/search?q=${encodeURIComponent(seed.query)}`);
    const section = page.getByRole("region", { name: "艺人", exact: true });
    const card = section.getByRole("link").filter({ hasText: seed.artist.name });
    await expect(card).toBeVisible();
    await expect(card.getByText(seed.artist.name, { exact: true })).toBeVisible();
    await expect(card.getByText(/^别名：/)).toHaveCount(0);
    const counts = [`${seed.artist.album_count} 张专辑`, `${seed.artist.track_count} 首曲目`];
    const meta = card.getByText(counts.join(" · "), { exact: true });
    await expect(meta).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    expect(await meta.evaluate((node) => node.scrollWidth - node.clientWidth)).toBeLessThanOrEqual(0);
    await expectNoHorizontalOverflow(page, "搜索艺人书架");
  });
}
