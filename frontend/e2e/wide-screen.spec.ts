import type { Locator, Page } from "@playwright/test";
import { albumGroup, albumGroups } from "../src/test/catalog-data";
import { singleVersionGroup } from "./support/albums-data";
import { seedMatches } from "../src/test/matches-data";
import { personalTracksOf, PERSONAL_LISTENER_ID, seedFavoriteAlbums, seedFavoriteTracks, seedPersonalTracks, seedPlaylist } from "../src/test/personal-data";
import type { ApiMock, MockOptions } from "./support/api-mock";
import { seedArtistsE2E } from "./support/artist-seed";
import { expectNoDocumentScroll, expectNoHorizontalOverflow } from "./support/checks";
import { expect, test } from "./support/fixtures";
import { openQueueScene } from "./support/queue";

// 大屏布局（DESIGN.md 响应式一节）：浏览类页面随窗口变宽、用满主内容区（上限 2400px），其余页面 1240px 居中，
// 设置页的分栏与内容合起来居中；≥1600px 封面网格每列至少 184px，全屏播放器两栏放大且唱臂完整。

const wideViewports = [
  { width: 1920, height: 1080 },
  { width: 2560, height: 1440 },
] as const;

/** 一行专辑卡片的列数：主内容区宽度减去页面左右内边距后，按每列至少 184px、列间距 16px 排。 */
const gridColumns: Record<number, number> = { 1920: 8, 2560: 11 };

type Scene = {
  name: string;
  options: MockOptions;
  /** 预置数据，返回要打开的地址与页面的 h1。 */
  prepare: (mock: ApiMock) => { path: string; title: string };
};

const browseScenes: Scene[] = [
  {
    name: "概览",
    options: { signedInAs: "curator" },
    prepare: (mock) => {
      mock.groups = albumGroups(12, (index) => ({ artwork: index % 2 === 0 }));
      mock.seedRecentPlays(8);
      return { path: "/", title: "概览" };
    },
  },
  {
    name: "专辑",
    options: { signedInAs: "listener" },
    prepare: (mock) => {
      mock.groups = albumGroups(30, (index) => ({ artwork: index % 2 === 0 }));
      return { path: "/albums", title: "专辑" };
    },
  },
  {
    name: "艺人",
    options: { signedInAs: "curator" },
    prepare: (mock) => {
      seedArtistsE2E(mock);
      return { path: "/artists", title: "艺人" };
    },
  },
  {
    name: "艺人详情",
    options: { signedInAs: "curator" },
    prepare: (mock) => {
      const seed = seedArtistsE2E(mock);
      return { path: `/artists/${seed.artist.id}`, title: seed.artist.name };
    },
  },
  {
    name: "搜索",
    options: { signedInAs: "listener" },
    prepare: (mock) => {
      const seed = seedArtistsE2E(mock, { merged: true });
      return { path: `/search?q=${encodeURIComponent(seed.query)}`, title: `搜索“${seed.query}”` };
    },
  },
  {
    name: "收藏",
    options: { signedInAs: "listener" },
    prepare: (mock) => {
      mock.groups = albumGroups(12, () => ({ artwork: true }));
      seedFavoriteAlbums(mock.personal, PERSONAL_LISTENER_ID, mock.groups);
      return { path: "/me/favorites", title: "我的收藏" };
    },
  },
  {
    name: "歌单列表",
    options: { signedInAs: "listener" },
    prepare: (mock) => {
      mock.groups = [albumGroup(91, { title: "歌单测试专辑", artwork: true, track_count: 2 })];
      const tracks = personalTracksOf(mock.personal.catalog).slice(0, 2);
      seedPersonalTracks(mock.personal, tracks);
      for (let index = 1; index <= 10; index += 1) {
        seedPlaylist(mock.personal, PERSONAL_LISTENER_ID, { name: `合成歌单 ${index}`, trackIds: tracks.map((track) => track.track_id) });
      }
      return { path: "/me/playlists", title: "我的歌单" };
    },
  },
];

const centeredScenes: Scene[] = [
  {
    name: "专辑详情",
    options: { signedInAs: "listener" },
    prepare: (mock) => {
      mock.groups = [singleVersionGroup()];
      return { path: `/albums/${singleVersionGroup().id}`, title: "Sample Symphonies" };
    },
  },
  {
    name: "我喜欢的音乐",
    options: { signedInAs: "listener" },
    prepare: (mock) => {
      mock.groups = [albumGroup(90, { title: "个人页测试专辑", artwork: true, track_count: 2 })];
      const tracks = personalTracksOf(mock.personal.catalog).slice(0, 2);
      seedPersonalTracks(mock.personal, tracks);
      seedFavoriteTracks(mock.personal, PERSONAL_LISTENER_ID, tracks);
      return { path: "/me/liked", title: "我喜欢的音乐" };
    },
  },
  {
    name: "待处理",
    options: { signedInAs: "curator" },
    prepare: (mock) => {
      seedMatches(mock.curation, mock);
      return { path: "/inbox", title: "待处理" };
    },
  },
  {
    name: "页面不存在",
    options: { signedInAs: "curator" },
    prepare: () => ({ path: "/nowhere", title: "页面不存在" }),
  },
];

type Edges = { left: number; right: number; width: number; mainLeft: number; mainRight: number };

/** 主内容区的可用区域（clientWidth，不含滚动条）与 element 的左右边缘。 */
async function edgesInMain(element: Locator): Promise<Edges> {
  return element.evaluate((node) => {
    const main = document.getElementById("main");
    if (main === null) throw new Error("没有主内容区");
    const mainBox = main.getBoundingClientRect();
    const mainLeft = mainBox.left + main.clientLeft;
    const box = node.getBoundingClientRect();
    return { left: box.left, right: box.right, width: box.width, mainLeft, mainRight: mainLeft + main.clientWidth };
  });
}

/** 页面容器：#main 下包住 h1 的那一层（Page 或 StatusPage 的根）。 */
function pageContainer(page: Page): Locator {
  return page.locator("#main > *").filter({ has: page.getByRole("heading", { level: 1 }) });
}

async function openScene(page: Page, scene: Scene, mock: ApiMock, label: string) {
  const { path, title } = scene.prepare(mock);
  await page.goto(path);
  await expect(page.getByRole("heading", { level: 1, name: title, exact: true }), `${label}：页面标题`).toBeVisible();
  await page.evaluate(() => document.fonts.ready);
}

async function expectNoOverflow(page: Page, label: string) {
  await expectNoHorizontalOverflow(page, label);
  await expectNoDocumentScroll(page, label);
}

/** 专辑网格第一行的卡片数。 */
async function firstRowColumns(page: Page): Promise<number> {
  const grid = page.getByRole("main").getByRole("list").filter({ has: page.getByRole("link", { name: /^Album 001/ }) });
  await expect(grid).toHaveCount(1);
  return grid.evaluate((list) => {
    const tops = [...list.children].map((item) => Math.round(item.getBoundingClientRect().top));
    const first = tops[0];
    return tops.filter((top) => top === first).length;
  });
}

for (const viewport of wideViewports) {
  const at = `@${viewport.width}×${viewport.height}`;

  test.describe(`大屏 ${at}`, () => {
    test.beforeEach(async ({ page }) => {
      await page.setViewportSize(viewport);
    });

    for (const scene of browseScenes) {
      test(`浏览类：${scene.name} 用满主内容区`, async ({ page, backend }) => {
        const label = `${scene.name} ${at}`;
        const mock = await backend.start(scene.options);
        await openScene(page, scene, mock, label);
        await expectNoOverflow(page, label);
        const edges = await edgesInMain(pageContainer(page));
        expect(edges.width, `${label}：主内容区还没到 2400px 上限`).toBeLessThan(2400);
        expect(Math.abs(edges.left - edges.mainLeft), `${label}：页面左边缘贴合主内容区`).toBeLessThanOrEqual(1);
        expect(Math.abs(edges.right - edges.mainRight), `${label}：页面右边缘贴合主内容区`).toBeLessThanOrEqual(1);
        if (scene.name === "专辑") expect(await firstRowColumns(page), `${label}：专辑网格一行的列数`).toBe(gridColumns[viewport.width]);
      });
    }

    for (const scene of centeredScenes) {
      test(`限宽：${scene.name} 1240px 居中`, async ({ page, backend }) => {
        const label = `${scene.name} ${at}`;
        const mock = await backend.start(scene.options);
        await openScene(page, scene, mock, label);
        await expectNoOverflow(page, label);
        const edges = await edgesInMain(pageContainer(page));
        expect(Math.abs(edges.width - 1240), `${label}：页面容器宽 1240px（实际 ${edges.width}px）`).toBeLessThanOrEqual(1);
        const leftGap = edges.left - edges.mainLeft;
        const rightGap = edges.mainRight - edges.right;
        expect(Math.abs(leftGap - rightGap), `${label}：左右留白相等（左 ${leftGap}px，右 ${rightGap}px）`).toBeLessThanOrEqual(1);
      });
    }

    test("设置：分栏与内容整体居中，切换分区时分栏不移动", async ({ page, backend }) => {
      const label = `设置 ${at}`;
      await backend.start({ signedInAs: "curator" });
      await page.goto("/settings/account");
      await expect(page.getByRole("heading", { level: 1, name: "账号", exact: true })).toBeVisible();
      await page.evaluate(() => document.fonts.ready);
      await expectNoOverflow(page, `${label} 账号`);
      const nav = page.getByRole("navigation", { name: "设置", exact: true });
      // 分栏与内容共同的外层：分栏的父元素。
      const settings = nav.locator("xpath=..");
      const outer = await edgesInMain(settings);
      const leftGap = outer.left - outer.mainLeft;
      const rightGap = outer.mainRight - outer.right;
      expect(leftGap, `${label}：分栏左边有留白`).toBeGreaterThan(1);
      expect(Math.abs(leftGap - rightGap), `${label}：左右留白相等（左 ${leftGap}px，右 ${rightGap}px）`).toBeLessThanOrEqual(1);
      const accountNav = await edgesInMain(nav);

      await nav.getByRole("link", { name: "曲库", exact: true }).click();
      await expect(page.getByRole("heading", { level: 1, name: "曲库", exact: true })).toBeVisible();
      await expectNoOverflow(page, `${label} 曲库`);
      const libraryNav = await edgesInMain(nav);
      expect(Math.abs(libraryNav.left - accountNav.left), `${label}：切到曲库后分栏横坐标不变`).toBeLessThanOrEqual(0.5);

      await nav.getByRole("link", { name: "账号", exact: true }).click();
      await expect(page.getByRole("heading", { level: 1, name: "账号", exact: true })).toBeVisible();
      const backNav = await edgesInMain(nav);
      expect(Math.abs(backNav.left - accountNav.left), `${label}：切回账号后分栏横坐标不变`).toBeLessThanOrEqual(0.5);
    });
  });
}

test("1440×900：专辑网格仍是 6 列", async ({ page, backend }) => {
  await page.setViewportSize({ width: 1440, height: 900 });
  const mock = await backend.start({ signedInAs: "listener" });
  await openScene(page, browseScenes[1] as Scene, mock, "专辑 @1440");
  expect(await firstRowColumns(page)).toBe(6);
});

type ArmFit = { scroll: { x: number; y: number }; visible: { left: number; top: number; right: number; bottom: number }; arm: { left: number; top: number; right: number; bottom: number } };

/** 全屏播放器左栏（唱机与控制台）用户能滚动的余量，以及唱臂图形相对左栏可见区域的位置。 */
async function measureLeftColumn(trackTitle: Locator, panelGroup: Locator): Promise<ArmFit> {
  const group = await panelGroup.elementHandle();
  return trackTitle.evaluate((title, side) => {
    // 左栏：标题的祖先里，与“歌词 / 接下来”所在右栏并排的那一层。
    let left: Element | null = title;
    while (left?.parentElement && side !== null && !left.parentElement.contains(side as Node)) left = left.parentElement;
    if (left === null || left.parentElement === null) throw new Error("找不到全屏播放器左栏");
    const deck = left.firstElementChild;
    const arm = deck?.querySelector(":scope > svg");
    if (arm == null) throw new Error("找不到唱臂");
    // 只量画出来的各段（底座、臂杆、唱头）：svg 外框旋转后比实际图形大。
    const rects = [...arm.children].map((node) => node.getBoundingClientRect());
    const box = left.getBoundingClientRect();
    const visibleLeft = box.left + left.clientLeft;
    const visibleTop = box.top + left.clientTop;
    return {
      // 横向：overflow-x 为 hidden 或 clip 时用户滚不动（超出的外框被裁掉，不出滚动条），否则余量必须为 0。
      scroll: { x: ["hidden", "clip"].includes(getComputedStyle(left).overflowX) ? 0 : left.scrollWidth - left.clientWidth, y: left.scrollHeight - left.clientHeight },
      visible: { left: visibleLeft, top: visibleTop, right: visibleLeft + left.clientWidth, bottom: visibleTop + left.clientHeight },
      arm: {
        left: Math.min(...rects.map((rect) => rect.left)),
        top: Math.min(...rects.map((rect) => rect.top)),
        right: Math.max(...rects.map((rect) => rect.right)),
        bottom: Math.max(...rects.map((rect) => rect.bottom)),
      },
    };
  }, group);
}

// 1600×1200 是高窗口：唱片按宽度（30vw）取值，而不是按高度。
for (const viewport of [{ width: 1600, height: 900 }, { width: 1600, height: 1200 }, ...wideViewports]) {
  test(`全屏播放器 @${viewport.width}×${viewport.height}：左栏不滚动，唱臂完整`, async ({ page, backend }) => {
    const label = `全屏播放器 @${viewport.width}×${viewport.height}`;
    // 关掉过渡，量到的是唱臂与外框的最终位置。
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize(viewport);
    const mock = await backend.start({ signedInAs: "listener" });
    const drawer = await openQueueScene(page, mock);
    await page.keyboard.press("Escape");
    await expect(drawer).toBeHidden();
    await page.getByRole("region", { name: "播放器", exact: true }).getByRole("button", { name: "打开全屏播放器", exact: true }).click();
    const dialog = page.getByRole("dialog").filter({ has: page.getByRole("button", { name: "收起全屏播放器", exact: true }) });
    const trackTitle = dialog.getByRole("heading", { level: 2, name: "队列曲目 2", exact: true });
    await expect(trackTitle).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const fit = await measureLeftColumn(trackTitle, dialog.getByRole("group", { name: "右栏内容", exact: true }));
    expect.soft(fit.scroll.y, `${label}：左栏纵向可滚动 ${fit.scroll.y}px`).toBeLessThanOrEqual(0);
    expect.soft(fit.scroll.x, `${label}：左栏横向可滚动 ${fit.scroll.x}px`).toBeLessThanOrEqual(0);
    const { arm, visible } = fit;
    const where = `唱臂 ${JSON.stringify(arm)}，左栏可见范围 ${JSON.stringify(visible)}`;
    expect.soft(arm.top, `${label}：唱臂上沿在左栏内（${where}）`).toBeGreaterThanOrEqual(visible.top);
    expect.soft(arm.left, `${label}：唱臂左沿在左栏内（${where}）`).toBeGreaterThanOrEqual(visible.left);
    expect.soft(arm.right, `${label}：唱臂右沿在左栏内（${where}）`).toBeLessThanOrEqual(visible.right);
    expect.soft(arm.bottom, `${label}：唱臂下沿在左栏内（${where}）`).toBeLessThanOrEqual(visible.bottom);
  });
}
