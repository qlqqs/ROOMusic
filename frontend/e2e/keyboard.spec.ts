import { albumGroup, albumGroups, seedEvidenceComparison } from "../src/test/catalog-data";
import { seedVersions } from "./support/albums-data";
import { expectVisibleFocusRing } from "./support/checks";
import { expect, test } from "./support/fixtures";
import { expectFocusStaysInDialog, focusedName, tabTo } from "./support/keyboard";
import { heading } from "./support/locators";
import { openSettings, tabBar } from "./support/settings";

// 只用键盘完成主要路径：登录、跳到主要内容、导航、停用确认对话框（焦点进入、约束、Esc 关闭、焦点恢复）、窄屏菜单。

test.describe("键盘", () => {
  test("只用键盘登录：Tab 到各字段，Enter 提交，焦点环可见", async ({ page, backend }) => {
    await backend.start();
    await page.goto("/");
    await expect(heading(page, "登录")).toBeVisible();

    await page.keyboard.press("Tab");
    await expect(page.getByLabel("用户名")).toBeFocused();
    await expectVisibleFocusRing(page, "用户名输入框");
    await page.keyboard.type("curator");
    await page.keyboard.press("Tab");
    await expect(page.getByLabel("密码")).toBeFocused();
    await page.keyboard.type("curator-password");
    await page.keyboard.press("Enter");
    await expect(heading(page, "概览")).toBeVisible();
  });

  test("跳转链接是第一个可聚焦元素，激活后焦点进入主内容区；导航用链接，Enter 激活", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await page.goto("/");
    await expect(heading(page, "概览")).toBeVisible();

    await page.keyboard.press("Tab");
    await expect(page.getByRole("link", { name: "跳到主要内容" })).toBeFocused();
    await expectVisibleFocusRing(page, "跳转链接");
    await page.keyboard.press("Enter");
    await expect(page.locator("main#main")).toBeFocused();

    await openSettings(page);
    await page.getByRole("navigation", { name: "设置", exact: true }).getByRole("link", { name: "成员" }).focus();
    await expectVisibleFocusRing(page, "导航链接");
    await page.keyboard.press("Enter");
    await expect(heading(page, "成员")).toBeVisible();
    // 导航后焦点回到主内容区，读屏用户得到页面变化的反馈。
    await expect(page.locator("main#main")).toBeFocused();
  });

  test("最近播放：卡片是整张的链接；“更多”菜单里的清除确认对话框约束焦点，Esc 还回焦点，Enter 确认后焦点到区块标题", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "listener" });
    mock.seedRecentPlays(3);
    await page.goto("/");
    const panel = page.getByRole("region", { name: "最近播放" });
    const cards = panel.getByRole("listitem").getByRole("link");
    await expect(cards).toHaveCount(3);
    await cards.first().focus();
    await expectVisibleFocusRing(page, "最近播放的卡片");

    const trigger = panel.getByRole("button", { name: "最近播放的更多操作" });
    await trigger.focus();
    await expectVisibleFocusRing(page, "最近播放的更多操作按钮");
    // Enter 打开菜单，焦点在唯一的“清除播放历史”上，再按 Enter 打开确认。
    await page.keyboard.press("Enter");
    await expect(page.getByRole("menuitem", { name: "清除播放历史" })).toBeFocused();
    await expectVisibleFocusRing(page, "清除播放历史菜单项");
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "清除播放历史？" });
    await expect(dialog).toBeVisible();
    // 初始焦点在“取消”上，避免回车直接确认。
    await expect(dialog.getByRole("button", { name: "取消" })).toBeFocused();
    await expectFocusStaysInDialog(page, dialog, 4);

    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();
    expect(mock.callsTo("DELETE", "/api/v1/me/plays")).toHaveLength(0);

    await page.keyboard.press("Enter");
    await expect(page.getByRole("menuitem", { name: "清除播放历史" })).toBeFocused();
    await page.keyboard.press("Enter");
    await expect(dialog).toBeVisible();
    await page.keyboard.press("Tab");
    expect(await focusedName(page)).toBe("清除播放历史");
    await page.keyboard.press("Enter");
    await expect(dialog).toBeHidden();
    expect(mock.callsTo("DELETE", "/api/v1/me/plays")).toHaveLength(1);
    // 打开对话框的“更多”按钮已经不存在：焦点到区块标题，读屏用户同时听到“已清除”的状态提示。
    await expect(panel.getByRole("heading", { level: 2, name: "最近播放" })).toBeFocused();
    await expect(page.getByRole("region", { name: "提示" }).getByText("已清除你的播放历史")).toBeVisible();
    await expect(cards).toHaveCount(0);
  });

  test("停用确认对话框：焦点进入且被约束，Esc 关闭并把焦点还给触发按钮，Enter 确认", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/library");
    // 停用在目录行尾的“更多”菜单里：Enter 打开菜单，End 到最后一项“停用目录”，Enter 打开确认。
    const trigger = page.getByRole("button", { name: "目录 classical-a 的更多操作" });
    await expect(trigger).toBeVisible();
    await trigger.focus();
    await page.keyboard.press("Enter");
    await page.keyboard.press("End");
    await expect(page.getByRole("menuitem", { name: "停用目录" })).toBeFocused();
    await expectVisibleFocusRing(page, "停用目录菜单项");
    await page.keyboard.press("Enter");

    const dialog = page.getByRole("dialog", { name: "停用目录“classical-a”？" });
    await expect(dialog).toBeVisible();
    // 初始焦点在“取消”上，避免回车直接确认。
    await expect(dialog.getByRole("button", { name: "取消" })).toBeFocused();
    await expectVisibleFocusRing(page, "对话框的取消按钮");

    await expectFocusStaysInDialog(page, dialog, 6);

    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();

    // 再次打开，用键盘走到确认按钮并确认。
    await page.keyboard.press("Enter");
    await page.keyboard.press("End");
    await page.keyboard.press("Enter");
    await expect(dialog).toBeVisible();
    await page.keyboard.press("Tab");
    expect(await focusedName(page)).toBe("停用目录");
    await page.keyboard.press("Enter");
    await expect(page.getByText(/已停用目录“classical-a”/)).toBeVisible();
    await expect(dialog).toBeHidden();
  });

  test("扫描记录：键盘翻页并进入详情，焦点环可见", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.seedHistory(25);
    await page.goto("/settings/library?tab=records");
    const nav = page.getByRole("navigation", { name: "扫描记录分页" });
    await expect(nav.locator('[aria-current="page"]')).toContainText("第 1 / 2 页");

    await nav.getByRole("link", { name: "第 2 页" }).focus();
    await page.keyboard.press("Tab");
    await expect(nav.getByRole("link", { name: "下一页" })).toBeFocused();
    await expectVisibleFocusRing(page, "下一页链接");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/settings\/library\?tab=records&scan_page=2$/);
    await expect(nav.locator('[aria-current="page"]')).toContainText("第 2 / 2 页");

    const detail = page.getByRole("table", { name: "扫描记录" }).getByRole("link", { name: /^查看详情/ }).first();
    await detail.focus();
    await expectVisibleFocusRing(page, "查看详情链接");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("heading", { level: 1, name: /的扫描$/ })).toBeVisible();
  });

  test("窄屏：顶栏搜索按钮 Enter 打开搜索对话框，焦点进输入框，Esc 关闭并还给按钮；标签栏“我的”进设置分栏", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await page.setViewportSize({ width: 375, height: 800 });
    await page.goto("/");
    await expect(heading(page, "概览")).toBeVisible();
    await expect(page.getByRole("button", { name: "菜单" })).toHaveCount(0);
    const search = page.getByRole("button", { name: "搜索全部音乐", exact: true });
    await search.focus();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "搜索全部音乐", exact: true });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole("combobox", { name: "搜索" })).toBeFocused();
    await expectFocusStaysInDialog(page, dialog, 3);
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(search).toBeFocused();

    const me = tabBar(page).getByRole("link", { name: "我的", exact: true });
    await me.focus();
    await expectVisibleFocusRing(page, "标签栏的“我的”");
    await page.keyboard.press("Enter");
    await expect(heading(page, "我的")).toBeVisible();
    await expect(me).toHaveAttribute("aria-current", "page");
    await page.getByRole("main").getByRole("link", { name: "设置", exact: true }).focus();
    await page.keyboard.press("Enter");
    await expect(heading(page, "账号")).toBeVisible();
    await page.getByRole("navigation", { name: "设置", exact: true }).getByRole("link", { name: "曲库" }).focus();
    await expectVisibleFocusRing(page, "曲库分栏链接");
    await page.keyboard.press("Enter");
    await expect(heading(page, "曲库")).toBeVisible();
    await expect(me).toHaveAttribute("aria-current", "page");
  });

  test("成员页：键盘完成新建（Tab 顺序与 Enter 提交）与对话框确认", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await page.goto("/settings/members");
    const createTrigger = page.getByRole("button", { name: "新建成员", exact: true });
    await createTrigger.focus();
    await page.keyboard.press("Enter");
    const createDialog = page.getByRole("dialog", { name: "新建成员", exact: true });
    await expect(createDialog.getByRole("heading", { name: "新建成员", exact: true })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(createDialog.getByRole("button", { name: "关闭", exact: true })).toBeFocused();
    await page.keyboard.press("Tab");
    await expect(createDialog.getByLabel("用户名")).toBeFocused();
    await page.keyboard.type("keyboard-user");
    await page.keyboard.press("Tab");
    await page.keyboard.type("correct horse battery");
    await page.keyboard.press("Tab");
    await page.keyboard.type("correct horse battery");
    await page.keyboard.press("Enter");
    await expect(page.getByText(/已创建成员“keyboard-user”/)).toBeVisible();

    // 行尾“更多”菜单：回车打开并聚焦第一项（重置密码…），下箭头到“退出所有设备…”。
    const trigger = page.getByRole("button", { name: "成员 keyboard-user 的更多操作" });
    await trigger.focus();
    await page.keyboard.press("Enter");
    await expect(page.getByRole("menuitem", { name: "重置密码…" })).toBeFocused();
    await page.keyboard.press("ArrowDown");
    await expect(page.getByRole("menuitem", { name: "退出所有设备…" })).toBeFocused();
    await page.keyboard.press("Enter");
    const dialog = page.getByRole("dialog", { name: "让成员“keyboard-user”退出所有设备？" });
    await expect(dialog.getByRole("button", { name: "取消" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dialog).toBeHidden();
    await expect(trigger).toBeFocused();
  });

  test("专辑主路径只用键盘完成：筛选词 → 需要关注 → 翻页 → 打开详情 → 切换版本 → 展开证据 → 返回列表，焦点始终可见", async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    // 每个专辑都需要关注，共 120 个：筛选后仍有三页；有三个版本的“Album Choral”是第二页的第一个。
    const choral = albumGroup(200, {
      title: "Album Choral",
      album_artist: "Berliner Philharmoniker",
      artist: "Berliner Philharmoniker",
      year: 1977,
      medium_count: 2,
      track_count: 12,
      release_count: 3,
      attention_count: 1,
      artwork: true,
    });
    mock.groups = [
      ...albumGroups(48, () => ({ attention_count: 1 })),
      choral,
      ...Array.from({ length: 71 }, (_, offset) => albumGroup(101 + offset, { attention_count: 1 })),
    ];
    const [, secondVersion] = seedVersions(mock, choral);
    if (secondVersion === undefined) throw new Error("缺少第二个版本的夹具");
    seedEvidenceComparison(mock, secondVersion);
    const cards = page.locator('a[href^="/albums/"]');
    const pager = page.getByRole("navigation", { name: "专辑分页" });

    await page.goto("/albums");
    await expect(cards).toHaveCount(48);

    // 筛选词：输入即写入地址（回车立即写入）。
    const search = page.getByRole("textbox", { name: "筛选专辑" });
    await search.focus();
    await expectVisibleFocusRing(page, "筛选框");
    await page.keyboard.type("Album");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/albums\?q=Album$/);

    // 需要关注：胶囊在筛选框前面（工具条左边胶囊、右边筛选与排序），Shift+Tab 倒回去，空格切换，立即生效。
    await page.keyboard.press("Shift+Tab");
    expect(await focusedName(page)).toBe("需要关注");
    await expectVisibleFocusRing(page, "需要关注");
    await page.keyboard.press("Space");
    await expect(page).toHaveURL(/\/albums\?q=Album&attention=required$/);
    await expect(page.getByRole("region", { name: "“Album”中需要关注的专辑" })).toBeVisible();

    // 翻页：从第 2 页链接 Tab 经过第 3 页链接到下一页。Enter 后焦点回到结果标题，Tab 是第一张卡片。
    await pager.getByRole("link", { name: "第 2 页" }).focus();
    await page.keyboard.press("Tab");
    await expect(pager.getByRole("link", { name: "第 3 页" })).toBeFocused();
    await page.keyboard.press("Tab");
    const next = pager.getByRole("link", { name: "下一页" });
    await expect(next).toBeFocused();
    await expectVisibleFocusRing(page, "下一页链接");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/albums\?q=Album&attention=required&page=2$/);
    const resultsHeading = page.getByRole("heading", { level: 2, name: "“Album”中需要关注的专辑" });
    await expect(resultsHeading).toBeFocused();
    await expectVisibleFocusRing(page, "结果标题");
    await page.keyboard.press("Tab");
    await expect(cards.first()).toContainText("Album Choral");
    await expect(cards.first()).toBeFocused();
    await expectVisibleFocusRing(page, "第一张卡片");

    // 打开详情：导航后焦点回到主内容区。
    await page.keyboard.press("Enter");
    await expect(heading(page, "Album Choral")).toBeVisible();
    await expect(page.locator("main#main")).toBeFocused();

    // 切换版本：Tab 到第二个发行（1989）的标签，Enter；只改查询参数，焦点留在链接上，当前版本随之变化。
    // 头部新增收藏与添加到歌单，给它们保留 Tab 停靠点，不直接聚焦版本链接。
    await tabTo(page, (name) => name.startsWith("1989 "), 20);
    await expectVisibleFocusRing(page, "1989 发行标签");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\?release=[0-9a-f-]{36}$/);
    const version2 = page.getByRole("navigation", { name: "发行" }).getByRole("link", { name: /^1989 / });
    await expect(version2).toHaveAttribute("aria-current", "page");
    await expect(version2).toBeFocused();
    await expect(page.locator("ol > li")).toHaveCount(13);

    // 逐个 Tab 经过曲目动作，展开取值来历，再打开一个字段的出处。
    await tabTo(page, (name) => name.startsWith("取值来历"), 60);
    await expectVisibleFocusRing(page, "取值来历");
    await page.keyboard.press("Enter");
    await expect(page.getByRole("list", { name: "与外部信息不同的字段" })).toBeVisible();
    await tabTo(page, (name) => name === "专辑艺人的出处");
    const source = page.getByRole("button", { name: "专辑艺人的出处" });
    await expectVisibleFocusRing(page, "专辑艺人的出处");
    await page.keyboard.press("Enter");
    const evidence = page.getByRole("dialog", { name: "专辑艺人的出处" });
    await expect(evidence.getByText("ALBUMARTIST", { exact: true })).toBeVisible();
    await expect(source).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(evidence).toBeHidden();
    await expect(source).toBeFocused();

    // 返回列表：恢复搜索词、筛选与页码。
    const back = page.getByRole("link", { name: "返回专辑列表" });
    await back.focus();
    await expectVisibleFocusRing(page, "返回专辑列表链接");
    await page.keyboard.press("Enter");
    await expect(page).toHaveURL(/\/albums\?q=Album&attention=required&page=2$/);
    await expect(heading(page, "专辑")).toBeVisible();
    await expect(pager.locator('[aria-current="page"]')).toContainText("第 2 / 3 页");
    await expect(cards.first()).toContainText("Album Choral");
  });
});
