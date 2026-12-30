import type { Locator, Page } from "@playwright/test";
import { mediaOf, releaseDetailOf } from "../src/test/catalog-data";
import { respondToGroupDefault } from "../src/test/governance-data";
import { LONG_ARTIST, LONG_TITLE, multiVersionGroup, seedVersions } from "./support/albums-data";
import type { ApiMock } from "./support/api-mock";
import { expectMinimumFontSize, expectNoHorizontalOverflow, expectNoSeriousViolations, expectVisibleFocusRing, widths } from "./support/checks";
import { expect, test } from "./support/fixtures";
import { expectFocusStaysInDialog, tabTo } from "./support/keyboard";
import { albumMoreButton, arrowToAlbumAction, chooseAlbumAction, openMenu } from "./support/album";
import { heading, uuidPattern } from "./support/locators";

// 默认版本与版本对比（M4）：管理员设定、改回与撤销默认版本，所有成员看到标签并打开对比对话框。
// 受控后端保持专辑的版本号、默认版本与记录的状态，所以页面能走完整的流程；宽度、axe 与键盘路径在真实浏览器里检查。

const album = () => multiVersionGroup();
const TITLE = "Symphony No. 9 in D minor, Op. 125 “Choral”";
const groupPath = () => `/albums/${album().id}`;
const defaultCalls = (mock: ApiMock) => mock.callsTo("POST", `/api/v1/release-groups/${album().id}/default`);

function start(mock: ApiMock) {
  mock.groups = [album()];
  return seedVersions(mock, album());
}

/** 预置：直接调用与页面共用的接口行为，把某个版本设为默认版本（专辑的版本号随之加一）。 */
function seedDefault(mock: ApiMock, releaseId: string | null, revision: number, keyIndex: number) {
  const result = respondToGroupDefault(mock.governance, album().id, `00000000-0000-4000-8000-${String(0xd000 + keyIndex).padStart(12, "0")}`, { expected_revision: revision, release_id: releaseId });
  if (result.status !== 200) throw new Error(`预置默认版本失败：${JSON.stringify(result.body)}`);
}

/** 头部概况里的曲目数：每个版本的曲目数不同，据此知道页面显示的是哪个版本。 */
const shownTracks = (page: Page) => page.getByRole("list", { name: "概况" }).locator("li").filter({ hasText: "曲目：" }).first();
const versionNav = (page: Page) => page.getByRole("navigation", { name: "发行" });
/** 生效中的默认发行的标签：读屏名以“默认发行”结尾，看得见的只有书签图标。 */
const defaultTag = (page: Page) => versionNav(page).getByRole("link", { name: /默认发行$/ });
const comparisonDialog = (page: Page) => page.getByRole("dialog", { name: "对比发行" });

test.describe("设定默认版本", () => {
  test("设为默认版本、改回自动选择与撤销：页面始终停在刚才的版本，版本导航与按钮随之变化", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    const versions = start(mock);
    await page.goto(`${groupPath()}?release=${versions[1]?.id}`);
    await expect(heading(page, TITLE)).toBeVisible();
    await expect(shownTracks(page)).toContainText("13 首");
    await expect(defaultTag(page)).toHaveCount(0);

    await chooseAlbumAction(page, "设为默认发行");
    await expect(page.getByText("已将此发行设为默认发行")).toBeVisible();
    const [set] = defaultCalls(mock);
    expect(set?.body).toEqual({ expected_revision: 1, release_id: versions[1]?.id });
    expect(set?.idempotencyKey).toMatch(uuidPattern);
    // 它成为代表版本：排在版本导航第一位并带书签，地址不再带 release，页面仍显示它。
    await expect(defaultTag(page)).toHaveText("1989");
    await expect(defaultTag(page).locator("svg.lucide-bookmark")).toBeVisible();
    await expect(versionNav(page).getByRole("link")).toHaveText(["1989", "1977", "2001"]);
    await expect(page).not.toHaveURL(/release=/);
    await expect(shownTracks(page)).toContainText("13 首");
    // “更多操作”里这一项随之变成“改回自动选择”。
    await albumMoreButton(page).click();
    await expect(openMenu(page).getByRole("menuitem", { name: "设为默认发行" })).toHaveCount(0);
    await openMenu(page).getByRole("menuitem", { name: "恢复为自动选择" }).click();
    await expect(page.getByText("已恢复为自动选择：此专辑默认显示年份最早的发行")).toBeVisible();
    expect(defaultCalls(mock)[1]?.body).toEqual({ expected_revision: 2, release_id: null });
    // 这个版本不再是代表版本，地址带上 release，页面还在它上面。
    await expect(page).toHaveURL(new RegExp(`release=${versions[1]?.id}`));
    await expect(shownTracks(page)).toContainText("13 首");
    await expect(defaultTag(page)).toHaveCount(0);

    await page.getByRole("button", { name: "撤销" }).click();
    await expect(page.getByText("已撤销默认发行调整")).toBeVisible();
    await expect(defaultTag(page)).toHaveText("1989");
    await expect(shownTracks(page)).toContainText("13 首");
    expect(mock.callsTo("POST", /\/revert$/)).toHaveLength(1);
  });

  test("只用键盘完成设定：Tab 到“更多操作”，方向键到“设为默认版本”，Enter 提交，焦点回到“更多操作”，提示里的“撤销”也能用键盘到达", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    start(mock);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await tabTo(page, (name) => name === "更多操作", 40);
    await expectVisibleFocusRing(page, "更多操作按钮");
    await arrowToAlbumAction(page, "设为默认发行");
    await expectVisibleFocusRing(page, "设为默认发行菜单项");
    await page.keyboard.press("Enter");
    await expect(page.getByText("已将此发行设为默认发行")).toBeVisible();
    // 提交之后焦点没有丢到页面顶部：回到打开菜单的“更多操作”，菜单里这一项现在叫“改回自动选择”。
    await expect(albumMoreButton(page)).toBeFocused();
    await arrowToAlbumAction(page, "恢复为自动选择");
    await page.keyboard.press("Escape");
    await expect(albumMoreButton(page)).toBeFocused();
    // 提示在页面末尾，从页头反向遍历可绕过整张专辑的曲目。
    await tabTo(page, (name) => name === "撤销", 45, "Shift+Tab");
    await expect(page.getByRole("region", { name: "提示" }).getByRole("button", { name: "撤销" })).toBeFocused();
    await expectVisibleFocusRing(page, "撤销按钮");
    await page.keyboard.press("Enter");
    await expect(page.getByText("已撤销默认发行调整")).toBeVisible();
  });

  test("普通成员没有设定入口，也不请求写接口；但看得到“默认版本”标签", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const versions = start(mock);
    seedDefault(mock, versions[2]?.id ?? null, 1, 1);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await expect(defaultTag(page)).toHaveText("2001");
    await albumMoreButton(page).click();
    await expect(openMenu(page).getByRole("menuitem")).toHaveText(["下一首播放", "加入队列"]);
    await expect(page.getByRole("menuitem", { name: "设为默认发行" })).toHaveCount(0);
    await expect(page.getByRole("menuitem", { name: "恢复为自动选择" })).toHaveCount(0);
    expect(defaultCalls(mock)).toHaveLength(0);
  });
});

test.describe("版本对比", () => {
  test("所有成员都能打开：正在查看的列高亮，与它不同的格左侧有竖线（浏览器里真的画出来），从列头切换版本后关闭对话框、焦点回到“对比”", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const versions = start(mock);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await page.getByRole("button", { name: "对比发行" }).click();
    const dialog = comparisonDialog(page);
    const table = dialog.getByRole("table", { name: "各个发行的对比" });
    await expect(table).toBeVisible();
    // 对比数据取自版本详情，里面都有版本说明 Remastered。
    await expect(table.getByRole("columnheader")).toHaveText(["项目", "1977 Remastered", "1989 Remastered", "2001 Remastered"]);

    // 正在查看的是代表版本：它那一列有底色、写“正在查看”，没有“查看此发行”。
    const background = (index: number) => table.getByRole("columnheader").nth(index).evaluate((element) => getComputedStyle(element).backgroundColor);
    const transparent = "rgba(0, 0, 0, 0)";
    expect(await background(1)).not.toBe(transparent);
    expect(await background(2)).toBe(transparent);
    await expect(table.getByText("正在查看", { exact: true })).toHaveCount(1);
    await expect(table.getByRole("link")).toHaveCount(2);

    // 曲目数各不相同：两个别的发行的格有竖线与读屏说明，基准列没有。
    const content = table.getByRole("row", { name: /^时长与曲目/ }).getByRole("cell");
    await expect(content).toHaveText([/12 首/, /13 首.*（与正在查看的发行不同）$/, /14 首.*（与正在查看的发行不同）$/]);
    const bar = (index: number) => content.nth(index).evaluate((element) => {
      const style = getComputedStyle(element, "::before");
      return { drawn: style.content !== "none", width: style.width, color: style.backgroundColor };
    });
    expect((await bar(0)).drawn).toBe(false);
    for (const index of [1, 2]) {
      const { drawn, width, color } = await bar(index);
      expect({ drawn, width }).toEqual({ drawn: true, width: "2px" });
      expect(color).not.toBe(transparent);
    }
    // 三个发行的格式与厂牌相同，收进“相同”；样本里的版本没有介质，两处都不出现。
    const shared = dialog.getByRole("list", { name: "各发行相同的项" });
    await expect(shared).toContainText("FLAC · 16 bit / 44.1 kHz");
    await expect(shared).toContainText("Sample Label");
    await expect(shared).not.toContainText("介质");
    await expect(table.getByRole("rowheader", { name: "介质" })).toHaveCount(0);

    await dialog.getByRole("link", { name: "查看此发行（1989 Remastered）" }).click();
    await expect(dialog).toBeHidden();
    await expect(page).toHaveURL(new RegExp(`release=${versions[1]?.id}`));
    await expect(shownTracks(page)).toContainText("13 首");
    await expect(page.getByRole("button", { name: "对比发行" })).toBeFocused();
  });

  test("只用键盘：Enter 打开，焦点先在标题上并被约束在对话框里，Esc 关闭后回到“对比发行”", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    start(mock);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await tabTo(page, (name) => name === "对比发行", 40);
    await expectVisibleFocusRing(page, "对比发行按钮");
    await page.keyboard.press("Enter");
    const dialog = comparisonDialog(page);
    await expect(dialog.getByRole("table", { name: "各个发行的对比" })).toBeVisible();
    await expect(dialog.getByRole("heading", { level: 2, name: "对比发行" })).toBeFocused();
    await expectFocusStaysInDialog(page, dialog, 10);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(page.getByRole("button", { name: "对比发行" })).toBeFocused();
  });

  // 第二个版本的标题、版本说明与厂牌都很长：每一格都要在自己的列里换行，不撑出对话框的横向滚动。
  const seedLongVersion = (mock: ApiMock, versions: ReturnType<typeof start>) => {
    const second = versions[1];
    if (second === undefined) throw new Error("没有第二个版本");
    mock.releases.set(second.id, releaseDetailOf({ ...second, title: LONG_TITLE.slice(0, 400), album_artist: LONG_ARTIST }, { edition: LONG_TITLE.slice(0, 300), label: LONG_ARTIST, catalog_number: "X".repeat(120) }));
    mock.groupDetails.set(album().id, { ...(mock.groupDetails.get(album().id) as NonNullable<ReturnType<typeof mock.groupDetails.get>>), releases: versions.map((version) => (version.id === second.id ? { ...version, title: LONG_TITLE.slice(0, 400) } : version)) });
  };

  test("五种宽度下对比对话框（长内容、含默认发行标签）在视野内、内部滚动、没有横向溢出，通过 axe", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    const versions = start(mock);
    seedLongVersion(mock, versions);
    seedDefault(mock, versions[2]?.id ?? null, 1, 1);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await page.getByRole("button", { name: "对比发行" }).click();
    const dialog = comparisonDialog(page);
    await expect(dialog.getByRole("table", { name: "各个发行的对比" })).toBeVisible();
    await expect(dialog.getByText("默认发行").first()).toBeVisible();
    const table = dialog.getByRole("table", { name: "各个发行的对比" });
    const stack = dialog.getByRole("list", { name: "各个发行的对比" });
    for (const width of widths) {
      await page.setViewportSize({ width, height: 600 });
      await page.evaluate(() => document.fonts.ready);
      // 窄于 640px 时逐个发行堆叠，其余是真正的表格。
      const stacked = width < 640;
      await expect(stacked ? stack : table).toBeVisible();
      await expect(stacked ? table : stack).toHaveCount(0);
      await expectNoHorizontalOverflow(page, `版本对比 @${width}px`);
      await expectMinimumFontSize(page, `版本对比 @${width}px`);
      await expectNoSeriousViolations(page, `版本对比 @${width}px`);
      const box = await dialog.boundingBox();
      expect(box?.x ?? -1, `对比对话框左边界 @${width}px`).toBeGreaterThanOrEqual(0);
      expect((box?.x ?? 0) + (box?.width ?? 0), `对比对话框右边界 @${width}px`).toBeLessThanOrEqual(width);
      expect(box?.width ?? 0, `对比对话框宽度 @${width}px`).toBeLessThanOrEqual(Math.min(1320, width - 32) + 0.5);
      // 对话框最高 90vh；内容更高时在对话框内部滚动，标题行与“关闭”始终可见。
      expect(box?.height ?? 0, `对比对话框高度 @${width}px`).toBeLessThanOrEqual(600 * 0.9 + 1);
      expect(await dialog.evaluate((element) => element.scrollWidth - element.clientWidth), `对比对话框内部横向溢出 @${width}px`).toBeLessThanOrEqual(0);
      await dialog.evaluate((element) => element.scrollTo({ top: element.scrollHeight }));
      await expect(dialog.getByRole("button", { name: "关闭" }), `滚到底之后“关闭”仍可见 @${width}px`).toBeInViewport();
      await dialog.evaluate((element) => element.scrollTo({ top: 0 }));
      if (stacked) {
        // 封面在左、各行的值在右；与正在查看的发行不同的值前面有圆点并加粗。
        const token = stack.locator('[data-state="differs"]').first();
        const style = await token.evaluate((element) => ({ weight: Number(getComputedStyle(element).fontWeight), dot: getComputedStyle(element, "::before").width, left: element.getBoundingClientRect().left, item: element.closest("li")?.getBoundingClientRect().left ?? 0 }));
        expect(style.weight, `不同的值加粗 @${width}px`).toBeGreaterThanOrEqual(600);
        expect(style.dot, `不同的值前面的圆点 @${width}px`).toBe("5px");
        expect(style.left - style.item, `值在封面右边 @${width}px`).toBeGreaterThanOrEqual(48);
      }
    }
  });

  test("1920px、八个发行：对话框自己不横向滚动，表格在里面滚动，图标栏固定，翻页按钮可用", async ({ page, backend }) => {
    await page.setViewportSize({ width: 1920, height: 1080 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const mock = await backend.start({ signedInAs: "listener" });
    const group = { ...album(), release_count: 8 };
    mock.groups = [group];
    seedVersions(mock, group, 8);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await page.getByRole("button", { name: "对比发行" }).click();
    const dialog = comparisonDialog(page);
    const table = dialog.getByRole("table", { name: "各个发行的对比" });
    await expect(table.getByRole("columnheader")).toHaveCount(9);

    const scroller = table.locator("xpath=..");
    const overflowOf = (target: Locator) => target.evaluate((element) => element.scrollWidth - element.clientWidth);
    expect(await overflowOf(scroller), "表格区域放不下八列").toBeGreaterThan(0);
    expect(await overflowOf(dialog), "对话框自己没有横向滚动").toBeLessThanOrEqual(0);
    await expectNoHorizontalOverflow(page, "八个发行的对比 @1920px");
    expect((await dialog.boundingBox())?.width ?? 0).toBeCloseTo(1320, 0);

    const rail = table.getByRole("rowheader").first();
    const railLeft = (await rail.boundingBox())?.x ?? -1;
    const previous = dialog.getByRole("button", { name: "发行：向前" });
    const next = dialog.getByRole("button", { name: "发行：向后" });
    // 到头的方向只是变淡，不停用。
    await expect(previous).toHaveAttribute("data-edge", "");
    await next.click();
    await expect.poll(() => scroller.evaluate((element) => element.scrollLeft)).toBeGreaterThan(0);
    await expect(previous).not.toHaveAttribute("data-edge");
    expect((await rail.boundingBox())?.x ?? -1, "图标栏固定在左边").toBeCloseTo(railLeft, 0);
    expect(await dialog.evaluate((element) => element.scrollLeft)).toBe(0);
  });

  /** 八个发行的专辑；tall 为真时每个发行有两种音频格式，厂牌、介质与流派也各不相同（行多、行高，矮窗口里要往下滚）。返回各发行。 */
  function startEight(mock: ApiMock, tall = false) {
    const group = { ...album(), release_count: 8 };
    mock.groups = [group];
    const versions = seedVersions(mock, group, 8);
    if (tall) {
      for (const [index, version] of versions.entries()) {
        mock.releases.set(version.id, releaseDetailOf(version, { label: `Sample Label ${index + 1}`, media_type: index % 2 === 0 ? "cd" : "sacd", source_type: "web", genres: [`Genre ${index + 1}`], media: mediaOf(version, (_medium, track) => (track % 2 === 0 ? { codec: "alac", bit_depth: 24, sample_rate: 96000 } : {})) }));
      }
    }
    return versions;
  }

  test("1280×640、八个发行：在对话框里往下滚，图标栏从吸顶标题下面经过，标题左端点到的始终是标题", async ({ page, backend }) => {
    await page.setViewportSize({ width: 1280, height: 640 });
    const mock = await backend.start({ signedInAs: "listener" });
    startEight(mock, true);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await page.getByRole("button", { name: "对比发行" }).click();
    const dialog = comparisonDialog(page);
    await expect(dialog.getByRole("table", { name: "各个发行的对比" })).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    await expect(dialog.locator(":scope > *").first()).toHaveCSS("transform", "none");
    const steps = await dialog.evaluate((element) => {
      const title = element.querySelector("h2") as HTMLElement;
      // 图标栏是每一行的第一格（列头两行的第一格也是，同样固定在左边）。
      const rails = [...element.querySelectorAll('[role="row"] > :first-child')];
      const found: { top: number; onTitle: boolean; railBehind: boolean }[] = [];
      const limit = element.scrollHeight - element.clientHeight;
      for (let top = 0; top <= limit; top += 8) {
        element.scrollTop = top;
        const box = title.getBoundingClientRect();
        const [x, y] = [box.left + 4, box.top + box.height / 2];
        const covers = (rect: DOMRect) => rect.left <= x && x <= rect.right && rect.top <= y && y <= rect.bottom;
        found.push({ top, onTitle: title.contains(document.elementFromPoint(x, y)), railBehind: rails.some((rail) => covers(rail.getBoundingClientRect())) });
      }
      return found;
    });
    expect(steps.some((step) => step.railBehind), "图标栏滚到了标题的位置（否则这条用例没有检查到东西）").toBe(true);
    expect(steps.filter((step) => !step.onTitle), "标题左端被盖住的滚动位置").toEqual([]);
  });

  test("1440px、八个发行、从第八个打开：正在查看的列滚进可见区，在图标栏右侧，焦点仍在标题上", async ({ page, backend }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    const mock = await backend.start({ signedInAs: "listener" });
    const versions = startEight(mock);
    await page.goto(`${groupPath()}?release=${versions[7]?.id}`);
    await expect(heading(page, TITLE)).toBeVisible();
    await page.getByRole("button", { name: "对比发行" }).click();
    const dialog = comparisonDialog(page);
    const table = dialog.getByRole("table", { name: "各个发行的对比" });
    await expect(table.getByRole("columnheader")).toHaveCount(9);
    await expect(dialog.locator(":scope > *").first()).toHaveCSS("transform", "none");
    // 正在查看的是最后一列；“正在查看”与列头在同一列里。
    const head = table.getByRole("columnheader").last();
    await expect(head).toHaveText("2061 Remastered");
    const edges = async (target: Locator) => {
      const box = await target.boundingBox();
      if (box === null) throw new Error("没有布局");
      return { left: box.x, right: box.x + box.width };
    };
    const visible = { left: (await edges(table.getByRole("rowheader").first())).right, right: (await edges(table.locator("xpath=.."))).right };
    for (const [label, target] of [["列头", head], ["“正在查看”", table.getByText("正在查看", { exact: true })]] as const) {
      const box = await edges(target);
      expect(box.left, `${label}在图标栏右侧`).toBeGreaterThanOrEqual(visible.left - 0.5);
      expect(box.right, `${label}没有超出滚动区`).toBeLessThanOrEqual(visible.right + 0.5);
    }
    await expect(dialog.getByRole("heading", { level: 2, name: "对比发行" })).toBeFocused();
    expect(await dialog.evaluate((element) => element.scrollLeft), "对话框自己没有横向滚动").toBe(0);
  });

  test("375px、一个发行没有年份且版本说明很长：没有横向溢出，名字不压住“查看”，标题左对齐；默认发行的名字没有被挤没", async ({ page, backend }) => {
    await page.setViewportSize({ width: 375, height: 800 });
    const mock = await backend.start({ signedInAs: "listener" });
    const versions = start(mock);
    const [first, second] = versions;
    if (first === undefined || second === undefined) throw new Error("没有两个版本");
    const edition = "30th Anniversary Super Deluxe Edition Remastered";
    const unknownYear = { ...second, year: null, edition };
    mock.releases.set(first.id, releaseDetailOf(first, { edition: "首批限定版" }));
    mock.releases.set(second.id, releaseDetailOf(unknownYear, { edition }));
    mock.groupDetails.set(album().id, { ...(mock.groupDetails.get(album().id) as NonNullable<ReturnType<typeof mock.groupDetails.get>>), releases: versions.map((version) => (version.id === second.id ? unknownYear : version)) });
    seedDefault(mock, first.id, 1, 1);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await page.getByRole("button", { name: "对比发行" }).click();
    const dialog = comparisonDialog(page);
    const items = dialog.getByRole("list", { name: "各个发行的对比" }).locator(":scope > li");
    await expect(items).toHaveCount(3);
    await page.evaluate(() => document.fonts.ready);
    await expect(dialog.locator(":scope > *").first()).toHaveCSS("transform", "none");
    await expectNoHorizontalOverflow(page, "没有年份的发行 @375px");
    expect(await dialog.evaluate((element) => element.scrollWidth - element.clientWidth), "对话框横向溢出").toBeLessThanOrEqual(0);

    /** 元素里文字实际画出来的范围（元素的盒子可能比文字宽，也可能比文字窄）。 */
    const textBox = (target: Locator) =>
      target.evaluate((element) => {
        const range = document.createRange();
        range.selectNodeContents(element);
        const { left, right, top, bottom } = range.getBoundingClientRect();
        return { left, right, top, bottom };
      });
    // 没有年份的发行排在最后。
    const unknown = items.last();
    const name = await textBox(unknown.getByText(edition, { exact: true }));
    const link = await textBox(unknown.getByRole("link", { name: `查看此发行（${edition}）` }));
    expect(name.right, `名字（到 ${name.right}）在“查看”（从 ${link.left}）左边`).toBeLessThanOrEqual(link.left);

    // 页头在这个宽度下居中，对话框不跟着居中。
    const title = dialog.getByRole("heading", { level: 2, name: "对比发行" });
    const titleBox = await title.boundingBox();
    expect(Math.abs((await textBox(title)).left - (titleBox?.x ?? -100)), "标题左对齐").toBeLessThanOrEqual(1);

    // 正在查看的正好是默认发行：“正在查看”与书签并排时，年份与区分项仍完整显示。
    const viewing = items.first();
    await expect(viewing.getByText("正在查看", { exact: true })).toBeVisible();
    await expect(viewing.locator("svg.lucide-bookmark")).toBeVisible();
    const detail = viewing.getByText("首批限定版", { exact: true });
    expect(await detail.evaluate((element) => element.scrollWidth - element.clientWidth), "区分项没有被省略").toBeLessThanOrEqual(0);
  });

  test("只剩一个发行：说明铺满对话框正文的宽度", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    const versions = start(mock);
    for (const version of versions.slice(1)) mock.hiddenReleases.add(version.id);
    await page.goto(groupPath());
    await expect(heading(page, TITLE)).toBeVisible();
    await page.getByRole("button", { name: "对比发行" }).click();
    const dialog = comparisonDialog(page);
    const notice = dialog.getByRole("status").filter({ hasText: "目前只有一个发行" });
    await expect(notice).toBeVisible();
    await expect(dialog.locator(":scope > *").first()).toHaveCSS("transform", "none");
    // 对话框正文是标题行后面的那一块，去掉它的内边距。
    const body = await dialog.getByRole("heading", { level: 2 }).locator("xpath=../following-sibling::*[1]").evaluate((element) => {
      const style = getComputedStyle(element);
      return element.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
    });
    expect(body, "正文有宽度").toBeGreaterThan(400);
    expect(Math.abs(((await notice.boundingBox())?.width ?? 0) - body), "说明与正文同宽").toBeLessThanOrEqual(1);
  });
});

test.describe("默认版本的记录", () => {
  test("五种宽度下操作记录页与“修改记录”里的默认版本记录（版本标题很长）没有横向溢出，通过 axe", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    const versions = start(mock);
    const second = versions[1];
    if (second === undefined) throw new Error("没有第二个版本");
    const title = LONG_TITLE.slice(0, 300);
    const longVersion = { ...second, title, album_title: title };
    mock.releases.set(second.id, releaseDetailOf(longVersion, { edition: LONG_TITLE.slice(0, 120) }));
    mock.groupDetails.set(album().id, { ...(mock.groupDetails.get(album().id) as NonNullable<ReturnType<typeof mock.groupDetails.get>>), releases: versions.map((version) => (version.id === second.id ? longVersion : version)) });
    seedDefault(mock, second.id, 1, 1);

    await page.goto("/settings/operations");
    const list = page.getByRole("group", { name: "操作记录" });
    await expect(list.getByText("设定默认发行", { exact: true })).toBeVisible();
    // 改动明细很长时，操作者的短名字仍在一行里，不在词中间断开（如“curato / r”）。
    await page.setViewportSize({ width: 1440, height: 900 });
    const actor = list.getByText("curator", { exact: true }).first();
    await expect(actor).toBeVisible();
    const lineHeight = await actor.evaluate((element) => parseFloat(getComputedStyle(element).lineHeight));
    expect((await actor.boundingBox())?.height ?? 0, "操作者占一行").toBeLessThan(lineHeight * 1.5);
    // 默认版本（标题很长的版本 2）是专辑的代表版本，对象链接的文字就是它的标题。
    await expect(list.getByRole("link", { name: LONG_TITLE.slice(0, 20) }).first()).toBeVisible();
    for (const width of widths) {
      await page.setViewportSize({ width, height: 900 });
      await page.evaluate(() => document.fonts.ready);
      await expectNoHorizontalOverflow(page, `默认发行记录（操作记录页） @${width}px`);
      await expectMinimumFontSize(page, `默认发行记录（操作记录页） @${width}px`);
      await expectNoSeriousViolations(page, `默认发行记录（操作记录页） @${width}px`);
    }

    await page.goto(groupPath());
    await expect(heading(page, LONG_TITLE.slice(0, 300))).toBeVisible();
    await page.locator("summary", { hasText: "修改记录" }).click();
    const timeline = page.getByRole("list", { name: "修改记录" });
    await timeline.getByRole("button", { name: /^设定默认发行/ }).click();
    await expect(timeline.getByText(/^默认发行：自动选择/)).toBeVisible();
    for (const width of widths) {
      await page.setViewportSize({ width, height: 900 });
      await page.evaluate(() => document.fonts.ready);
      await expectNoHorizontalOverflow(page, `默认发行记录（修改记录） @${width}px`);
      await expectNoSeriousViolations(page, `默认发行记录（修改记录） @${width}px`);
    }
  });
});
