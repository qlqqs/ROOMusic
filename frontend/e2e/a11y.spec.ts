import { openSettingsScene, settingsScenes } from "./support/settings";
import { accountAxeScenes, chooseMemberAction, openAccountScene } from "./support/account-password";
import type { Page } from "@playwright/test";
import { sampleBody } from "../src/test/api-samples";
import { albumGroup, albumGroups, seedEvidenceComparison } from "../src/test/catalog-data";
import { personalTracksOf, PERSONAL_LISTENER_ID, seedFavoriteTracks, seedPersonalTracks, seedPlaylist } from "../src/test/personal-data";
import { LONG_TITLE, longContentGroup, multiVersionGroup, seedLongContent, seedVersions, singleVersionGroup } from "./support/albums-data";
import type { DiagnosticsPageDTO } from "../src/features/library/api/decoders";
import type { ApiMock, MockOptions } from "./support/api-mock";
import { axeViolations, expectMinimumFontSize, expectNoSeriousViolations } from "./support/checks";
import { expect, test } from "./support/fixtures";
import { heading } from "./support/locators";
import { openQueueScene } from "./support/queue";
import { chooseRootAction, openAddRoot, rootItem, rootMenuButton } from "./support/library";

// 无障碍扫描：每个页面状态用 axe（WCAG 2.1 A 与 AA）扫描，serious 或 critical 即失败，并检查最小字号。
// 除了默认状态，还覆盖对话框打开、错误提示、字段错误与窄屏菜单，这些状态的结构与默认状态不同。

type State = {
  name: string;
  options: MockOptions;
  /** 到达要扫描的状态；返回前页面应已稳定。 */
  reach: (page: Page, mock: ApiMock) => Promise<void>;
};

const failedScan = (mock: ApiMock) => {
  const diagnostics = sampleBody("scans/diagnostics-multiple-kinds") as DiagnosticsPageDTO;
  const scan = mock.seedScan({ status: "failed", finished_at: "2026-01-02T00:01:00Z", diagnostics: diagnostics.summary });
  mock.diagnostics.set(scan.id, diagnostics);
  return scan;
};

const states: State[] = [
  {
    name: "我喜欢的音乐",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = albumGroup(90, { title: "个人页测试专辑", artwork: true, track_count: 2 });
      mock.groups = [group];
      const tracks = personalTracksOf(mock.personal.catalog).slice(0, 2);
      seedPersonalTracks(mock.personal, tracks);
      seedFavoriteTracks(mock.personal, PERSONAL_LISTENER_ID, tracks);
      await page.goto("/me/liked");
      await expect(page.getByRole("table", { name: "收藏的曲目" })).toBeVisible();
    },
  },
  {
    name: "歌单详情",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = albumGroup(91, { title: "个人页测试专辑", artwork: true, track_count: 2 });
      mock.groups = [group];
      const tracks = personalTracksOf(mock.personal.catalog).slice(0, 2);
      seedPersonalTracks(mock.personal, tracks);
      seedPlaylist(mock.personal, PERSONAL_LISTENER_ID, { id: "00000000-0000-4000-8000-000000000091", name: "个人页测试歌单", trackIds: tracks.map((track) => track.track_id) });
      await page.goto("/me/playlists/00000000-0000-4000-8000-000000000091");
      await expect(page.getByRole("table", { name: "歌单曲目" })).toBeVisible();
    },
  },
  {
    name: "登录",
    options: {},
    reach: async (page) => {
      await page.goto("/");
      await expect(heading(page, "登录")).toBeVisible();
    },
  },
  {
    name: "登录（错误提示）",
    options: {},
    reach: async (page) => {
      await page.goto("/");
      await page.getByLabel("用户名").fill("curator");
      await page.getByLabel("密码").fill("wrong password");
      await page.getByRole("button", { name: "登录" }).click();
      await expect(page.getByRole("alert")).toBeVisible();
    },
  },
  {
    name: "初始化（字段错误）",
    options: { setupRequired: true },
    reach: async (page) => {
      await page.goto("/");
      await page.getByRole("button", { name: "创建管理员并登录" }).click();
      await expect(page.getByText("请输入用户名。")).toBeVisible();
    },
  },
  {
    name: "概览（管理员）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      mock.seedScan({}, true);
      await page.goto("/");
      await expect(page.getByRole("region", { name: "资料库状态" }).getByRole("progressbar", { name: "扫描进度" })).toBeVisible();
    },
  },
  {
    name: "概览（成员）",
    options: { signedInAs: "listener" },
    reach: async (page) => {
      await page.goto("/");
      await expect(heading(page, "概览")).toBeVisible();
      await expect(page.getByRole("region", { name: "资料库状态" }).getByText("没有正在运行的扫描")).toBeVisible();
    },
  },
  {
    name: "概览（最近播放八张，有封面与无封面）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      mock.seedRecentPlays(8);
      await page.goto("/");
      await expect(page.getByRole("region", { name: "最近播放" }).getByRole("link")).toHaveCount(9);
      await expect(page.getByRole("link", { name: "全部历史", exact: true })).toHaveAttribute("href", "/me/history");
    },
  },
  {
    name: "概览（最近播放，清除确认对话框）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      mock.seedRecentPlays(3);
      await page.goto("/");
      await page.getByRole("button", { name: "最近播放的更多操作" }).click();
      await page.getByRole("menuitem", { name: "清除播放历史" }).click();
      await expect(page.getByRole("dialog", { name: "清除播放历史？" })).toBeVisible();
    },
  },
  {
    name: "概览（最近播放，清除后的空态与提示）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      mock.seedRecentPlays(3);
      await page.goto("/");
      await page.getByRole("button", { name: "最近播放的更多操作" }).click();
      await page.getByRole("menuitem", { name: "清除播放历史" }).click();
      await page.getByRole("dialog", { name: "清除播放历史？" }).getByRole("button", { name: "清除播放历史" }).click();
      await expect(page.getByText("已清除你的播放历史")).toBeVisible();
    },
  },
  {
    name: "概览（最近播放读取失败）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      mock.forbid.add("GET /api/v1/me/plays/recent-releases");
      await page.goto("/");
      await expect(page.getByRole("region", { name: "最近播放" }).getByRole("alert")).toBeVisible();
    },
  },
  {
    name: "专辑列表（有封面、需要关注与多版本）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      mock.brokenArtworks.add("cover-002.png");
      await page.goto("/albums");
      await expect(page.getByText("共 12 张专辑")).toBeVisible();
      await expect(page.getByText("封面无法加载")).toBeVisible();
    },
  },
  {
    name: "歌曲列表（同一首歌的两个发行）",
    options: { signedInAs: "listener" },
    reach: async (page) => {
      await page.goto("/songs");
      const table = page.getByRole("table", { name: "歌曲" });
      await expect(table.getByRole("rowheader", { name: "First Light" })).toHaveCount(2);
      await expect(table.getByText("2026 Remaster", { exact: true })).toBeVisible();
    },
  },
  {
    name: "专辑列表（多页，第二页）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      mock.groups = albumGroups(100, (index) => ({ artwork: index % 2 === 0, attention_count: index % 7 === 0 ? 1 : 0 }));
      await page.goto("/albums?page=2");
      const pagination = page.getByRole("navigation", { name: "专辑分页" });
      const current = pagination.locator('[aria-current="page"]');
      await expect(current).toContainText("第 2 / 3 页");
      const total = current.getByText("/ 3", { exact: true });
      const pageLink = pagination.getByRole("link", { name: "第 3 页", exact: true });
      if (page.viewportSize()?.width === 375) {
        await expect(total).toBeVisible();
        await expect(pageLink).toHaveCount(0);
        await expect(pagination.getByRole("link")).toHaveCount(2);
      } else {
        await expect(total).toBeHidden();
        await expect(pageLink).toBeVisible();
      }
    },
  },
  {
    name: "专辑列表（搜索结果）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/albums?q=Album%200&attention=required");
      await expect(page.getByRole("region", { name: "“Album 0”中需要关注的专辑" })).toBeVisible();
    },
  },
  {
    name: "专辑列表（没有符合条件的专辑）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/albums?q=nothing");
      await expect(page.getByText("没有符合条件的专辑", { exact: true })).toBeVisible();
      await expect(page.getByRole("link", { name: "清除筛选" })).toBeVisible();
    },
  },
  {
    name: "专辑列表（筛选词过长的字段错误）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/albums");
      // 即时筛选：停止输入之后就检查，不需要提交。
      await page.getByRole("textbox", { name: "筛选专辑" }).fill("长".repeat(70));
      await expect(page.getByText("筛选词过长。")).toBeVisible();
    },
  },
  {
    name: "专辑列表（空库，管理员）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      mock.groups = [];
      await page.goto("/albums");
      await expect(page.getByText("曲库中还没有专辑", { exact: true })).toBeVisible();
      await expect(page.getByRole("link", { name: "添加音乐目录" })).toBeVisible();
    },
  },
  {
    name: "专辑列表（空库，成员）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      mock.groups = [];
      await page.goto("/albums");
      await expect(page.getByText("曲库中还没有专辑", { exact: true })).toBeVisible();
      await expect(page.getByText("管理员添加音乐并扫描后，专辑会显示在这里。", { exact: true })).toBeVisible();
      await expect(page.getByRole("link", { name: "添加音乐目录" })).toHaveCount(0);
    },
  },
  {
    name: "专辑列表（长内容）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const long = longContentGroup();
      seedLongContent(mock, long);
      mock.groups = [long, ...albumGroups(11, () => ({ artwork: true }))];
      await page.goto("/albums");
      await expect(page.getByText("共 12 张专辑")).toBeVisible();
    },
  },
  {
    name: "专辑详情（单版本）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = singleVersionGroup();
      mock.groups = [group];
      await page.goto(`/albums/${group.id}`);
      await expect(heading(page, "Sample Symphonies")).toBeVisible();
      await expect(page.getByRole("region", { name: /^第 2 张/ })).toBeVisible();
    },
  },
  {
    name: "专辑详情（多版本，多介质，需要关注）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      seedVersions(mock, group);
      await page.goto(`/albums/${group.id}`);
      await expect(page.getByRole("navigation", { name: "发行" })).toBeVisible();
      await expect(page.getByRole("region", { name: /^第 2 张/ })).toBeVisible();
    },
  },
  {
    name: "专辑详情（对比发行对话框，含默认发行）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      const versions = seedVersions(mock, group);
      const detail = mock.groupDetails.get(group.id);
      if (detail === undefined) throw new Error("没有组详情");
      mock.groupDetails.set(group.id, { ...detail, default_release_id: versions[0]?.id ?? null });
      await page.goto(`/albums/${group.id}?release=${versions[1]?.id}`);
      await page.getByRole("button", { name: "对比发行" }).click();
      const dialog = page.getByRole("dialog", { name: "对比发行" });
      await expect(dialog.getByText("正在查看", { exact: true })).toBeVisible();
      await expect(dialog.getByText("默认发行", { exact: true })).toBeVisible();
    },
  },
  {
    name: "专辑详情（成员展开取值来历）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      seedVersions(mock, group);
      seedEvidenceComparison(mock, group.representative);
      await page.goto(`/albums/${group.id}`);
      await page.locator("summary", { hasText: "取值来历" }).click();
      await expect(page.getByRole("list", { name: "与外部信息不同的字段" })).toBeVisible();
    },
  },
  {
    name: "专辑详情（管理员查看出处）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      seedVersions(mock, group);
      seedEvidenceComparison(mock, group.representative);
      await page.goto(`/albums/${group.id}`);
      await page.locator("summary", { hasText: "取值来历" }).click();
      await page.getByRole("button", { name: "专辑艺人的出处" }).click();
      await expect(page.getByRole("dialog", { name: "专辑艺人的出处" }).getByText("3 个文件")).toBeVisible();
    },
  },
  {
    name: "专辑详情（出处读取被拒绝）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      const group = singleVersionGroup();
      mock.groups = [group];
      mock.forbid.add(`GET /api/v1/releases/${group.representative.id}/evidence`);
      seedEvidenceComparison(mock, group.representative);
      await page.goto(`/albums/${group.id}`);
      await page.locator("summary", { hasText: "取值来历" }).click();
      await page.getByRole("button", { name: "专辑艺人的出处" }).click();
      await expect(page.getByRole("alert")).toBeVisible();
    },
  },
  {
    name: "专辑详情（封面加载失败）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = singleVersionGroup();
      mock.groups = [group];
      mock.brokenArtworks.add("cover-001.png");
      await page.goto(`/albums/${group.id}`);
      await expect(page.getByRole("button", { name: "重新加载封面" })).toBeVisible();
    },
  },
  {
    name: "专辑详情（没有封面）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = { ...singleVersionGroup(), representative: { ...singleVersionGroup().representative, artwork: null } };
      mock.groups = [group];
      await page.goto(`/albums/${group.id}`);
      await expect(page.getByRole("img", { name: "《Sample Symphonies》没有封面" })).toBeVisible();
    },
  },
  {
    name: "专辑详情（所选版本已不可见）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const group = multiVersionGroup();
      mock.groups = [group];
      const versions = seedVersions(mock, group);
      mock.hiddenReleases.add(versions[1]?.id ?? "");
      await page.goto(`/albums/${group.id}?release=${versions[1]?.id}`);
      await expect(page.getByText("此发行已不存在")).toBeVisible();
    },
  },
  {
    name: "专辑详情（长内容）",
    options: { signedInAs: "listener" },
    reach: async (page, mock) => {
      const long = longContentGroup();
      seedLongContent(mock, long);
      mock.groups = [long];
      await page.goto(`/albums/${long.id}`);
      await expect(heading(page, LONG_TITLE)).toBeVisible();
      await expect(page.getByRole("region", { name: /^第 12 张/ })).toBeVisible();
    },
  },
  {
    name: "专辑不存在",
    options: { signedInAs: "listener" },
    reach: async (page) => {
      await page.goto("/albums/00000000-0000-4000-8000-0000000000aa");
      await expect(heading(page, "专辑不存在")).toBeVisible();
    },
  },
  {
    name: "曲库",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/settings/library");
      await expect(rootItem(page, "classical-a")).toBeVisible();
    },
  },
  {
    name: "曲库（扫描记录，第一页）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      mock.seedHistory(25);
      await page.goto("/settings/library?tab=records");
      await expect(page.getByRole("table", { name: "扫描记录" })).toBeVisible();
      await expect(page.getByRole("navigation", { name: "扫描记录分页" }).locator('[aria-current="page"]')).toContainText("第 1 / 2 页");
    },
  },
  {
    name: "曲库（扫描记录，末页）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      mock.seedHistory(25);
      await page.goto("/settings/library?tab=records&scan_page=2");
      await expect(page.getByRole("navigation", { name: "扫描记录分页" }).locator('[aria-current="page"]')).toContainText("第 2 / 2 页");
    },
  },
  {
    name: "曲库（停用确认对话框）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/settings/library");
      await chooseRootAction(page, "classical-a", "停用目录");
      await expect(page.getByRole("dialog", { name: "停用目录“classical-a”？" })).toBeVisible();
    },
  },
  {
    name: "曲库（目录菜单）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/settings/library");
      await rootMenuButton(page, "classical-a").click();
      await expect(page.getByRole("menu", { name: "目录 classical-a 的更多操作" }).getByRole("menuitem", { name: "停用目录" })).toBeVisible();
    },
  },
  {
    name: "曲库（添加后的结果提示）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/settings/library");
      const dialog = await openAddRoot(page);
      await dialog.getByLabel("目录路径").fill("/music/accessible");
      await dialog.getByRole("button", { name: "添加目录", exact: true }).click();
      await expect(dialog).toBeHidden();
      const notice = page.getByRole("region", { name: "提示" }).getByRole("status").filter({ hasText: "已添加目录“accessible”" });
      await expect(notice).toBeVisible();
      await expect(notice).toHaveCSS("opacity", "1");
    },
  },
  {
    name: "曲库（添加对话框的字段错误）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/settings/library");
      const dialog = await openAddRoot(page);
      await dialog.getByLabel("目录路径").fill("/etc");
      await dialog.getByRole("button", { name: "添加目录", exact: true }).click();
      await expect(dialog.getByLabel("目录路径")).toHaveAttribute("aria-invalid", "true");
    },
  },
  {
    name: "扫描详情（运行中）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      mock.scanFinishesAfterReads = null;
      const scan = mock.seedScan({}, true);
      await page.goto(`/settings/library/scans/${scan.id}`);
      await expect(page.getByRole("button", { name: "取消扫描" })).toBeVisible();
    },
  },
  {
    name: "扫描详情（失败，多类诊断）",
    options: { signedInAs: "curator" },
    reach: async (page, mock) => {
      const scan = failedScan(mock);
      await page.goto(`/settings/library/scans/${scan.id}`);
      const diagnostics = page.getByRole("region", { name: /^诊断/ });
      await expect(diagnostics.getByRole("heading", { level: 3 })).toHaveCount(4);
    },
  },
  {
    name: "成员",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/settings/members");
      await expect(page.getByRole("rowheader", { name: /^listener/ })).toBeVisible();
    },
  },
  {
    name: "成员（对自己的确认对话框）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/settings/members");
      await chooseMemberAction(page, "curator", "停用…");
      await expect(page.getByRole("dialog", { name: "停用成员“curator”？" })).toBeVisible();
    },
  },
  {
    name: "成员（字段错误与重复用户名）",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/settings/members");
      await page.getByRole("button", { name: "新建成员", exact: true }).click();
      await page.getByLabel("用户名").fill("listener");
      await page.getByLabel("密码", { exact: true }).fill("correct horse battery");
      await page.getByLabel("确认密码").fill("correct horse battery");
      await page.getByRole("button", { name: "创建", exact: true }).click();
      await expect(page.getByText("用户名已存在，请使用其他用户名。")).toBeVisible();
    },
  },
  {
    name: "页面不存在",
    options: { signedInAs: "curator" },
    reach: async (page) => {
      await page.goto("/nowhere");
      await expect(heading(page, "页面不存在")).toBeVisible();
    },
  },
  {
    name: "需要管理员权限",
    options: { signedInAs: "listener" },
    reach: async (page) => {
      await page.goto("/settings/members");
      await expect(heading(page, "需要管理员权限")).toBeVisible();
    },
  },
  {
    name: "服务不可用",
    options: { failSetupStatusTimes: 99 },
    reach: async (page) => {
      await page.goto("/");
      await expect(heading(page, "暂时无法使用")).toBeVisible();
    },
  },
];

test.describe("axe 扫描（桌面 1280px）", () => {
  test.use({ viewport: { width: 1280, height: 900 } });
  for (const state of states) {
    test(state.name, async ({ page, backend }) => {
      const mock = await backend.start(state.options);
      await state.reach(page, mock);
      await page.evaluate(() => document.fonts.ready);
      await expectNoSeriousViolations(page, state.name);
      await expectMinimumFontSize(page, state.name);
    });
  }
});

test.describe("axe 扫描（手机 375px）", () => {
  test.use({ viewport: { width: 375, height: 800 } });
  for (const state of states) {
    test(state.name, async ({ page, backend }) => {
      const mock = await backend.start(state.options);
      await state.reach(page, mock);
      await page.evaluate(() => document.fonts.ready);
      await expectNoSeriousViolations(page, `${state.name}（375px）`);
      await expectMinimumFontSize(page, `${state.name}（375px）`);
    });
  }

  test("窄屏搜索对话框", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await page.goto("/");
    await page.getByRole("button", { name: "搜索全部音乐", exact: true }).click();
    await expect(page.getByRole("dialog", { name: "搜索全部音乐", exact: true })).toBeVisible();
    await expectNoSeriousViolations(page, "窄屏搜索对话框");
    await expectMinimumFontSize(page, "窄屏搜索对话框");
  });

  test("窄屏“我的”页与底部标签栏", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await page.goto("/me");
    await expect(page.getByRole("heading", { level: 1, name: "我的", exact: true })).toBeVisible();
    await expect(page.getByRole("navigation", { name: "主导航", exact: true }).getByRole("link", { name: "我的", exact: true })).toHaveAttribute("aria-current", "page");
    await page.evaluate(() => document.fonts.ready);
    await expectNoSeriousViolations(page, "窄屏“我的”页");
    await expectMinimumFontSize(page, "窄屏“我的”页");
  });
});

test.describe("账户密码：axe全部规则无违规", () => {
  for (const width of [375, 1280]) {
    for (const scene of accountAxeScenes) {
      test(`${scene} @${width}px`, async ({ page, backend }) => {
        await page.setViewportSize({ width, height: 900 });
        const mock = await backend.start({ signedInAs: "curator" });
        await openAccountScene(page, mock, scene);
        await page.evaluate(() => document.fonts.ready);
        // 包含对话框内成功和关闭后的身份区；成功结果的描述与焦点由共用场景同时断言。
        const violations = await axeViolations(page);
        expect(violations.map(({ id, impact, nodes }) => ({ id, impact, targets: nodes.map(({ target }) => target) })), `${scene} @${width}px：axe全部违规为空`).toEqual([]);
        await expectMinimumFontSize(page, `${scene} @${width}px`);
      });
    }
  }
});

test.describe("设置与用户菜单：axe", () => {
  for (const width of [1440, 375]) {
    for (const scene of settingsScenes) {
      test(`${scene} @${width}px`, async ({ page, backend }) => {
        await page.setViewportSize({ width, height: 1000 });
        await backend.start({ signedInAs: "curator" });
        await openSettingsScene(page, scene);
        await page.evaluate(() => document.fonts.ready);
        await expectNoSeriousViolations(page, `${scene} @${width}px`);
        await expectMinimumFontSize(page, `${scene} @${width}px`);
      });
    }
  }
});


for (const width of [390, 1440]) {
  test(`${width}px：队列抽屉收起、展开与更多菜单的无障碍`, async ({ page, backend }) => {
    await page.setViewportSize({ width, height: 900 });
    const mock = await backend.start({ signedInAs: "listener" });
    const drawer = await openQueueScene(page, mock);
    await expectNoSeriousViolations(page, "队列已播放默认收起");
    const played = drawer.getByRole("button", { name: "已播放 1 首", exact: true });
    await played.click();
    await expect(played).toHaveAttribute("aria-expanded", "true");
    await expect(drawer.getByRole("button", { name: "播放《队列曲目 1》", exact: true })).toBeVisible();
    await expectNoSeriousViolations(page, "队列已播放展开");
    await drawer.getByRole("button", { name: "《队列曲目 4》的更多操作", exact: true }).click();
    await expect(page.getByRole("menuitem", { name: "播放此项", exact: true })).toBeFocused();
    await expect(page.getByRole("menuitem", { name: "下移", exact: true })).toBeDisabled();
    await expectNoSeriousViolations(page, "队列更多操作");
    await expectMinimumFontSize(page, "队列更多操作");
  });
}
