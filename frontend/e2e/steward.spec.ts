import type { Locator } from "@playwright/test";
import { expectNoHorizontalOverflow, expectNoSeriousViolations } from "./support/checks";
import { expect, test } from "./support/fixtures";
import { heading } from "./support/locators";
import { tabBar } from "./support/settings";
import { installStewardMock, seedConversation } from "./support/steward";

// 管家对话的冒烟：真实浏览器里的面板、整页、手机布局与流式回答的渲染。管家接口由 support/steward.ts 受控响应，
// 运行流一次性返回整段 SSE；行为细节（停止、重试、出错、会话管理）由 Vitest 的页面级测试覆盖。

test.describe("管家对话", () => {
  test("桌面：顶栏打开面板，发消息，看到工具摘要与表格回答，展开到整页", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await installStewardMock(page);
    await page.goto("/");
    await expect(heading(page, "概览")).toBeVisible();

    await page.getByRole("button", { name: "小蓝", exact: true }).click();
    const panel = page.getByRole("complementary", { name: "小蓝" });
    await expect(panel).toBeVisible();
    await expect(heading(page, "概览")).toBeVisible();
    const input = panel.getByRole("textbox", { name: "询问小蓝" });
    await expect(input).toBeFocused();
    await input.fill("贝九有几版？");
    await input.press("Enter");

    await expect(panel.getByText("贝九有几版？", { exact: true }).first()).toBeVisible();
    const summary = panel.getByText(/^查询 1 次，用时 .+$/);
    const narration = panel.getByText("我查一下。", { exact: true });
    await expect(summary).toBeVisible();
    await expect(narration).toBeHidden();
    const table = panel.getByRole("table");
    await expect(table.getByRole("cell", { name: "拜罗伊特" })).toBeVisible();
    await expect(table.getByRole("cell", { name: "1942" })).toBeVisible();
    const usage = panel.getByRole("button", { name: "本轮用量" });
    await usage.click();
    for (const text of ["输入 1.2K", "输出 500", "缓存读取 2.4K（命中 50%）", "缓存创建 1.2K"]) {
      await expect(panel.getByText(text, { exact: true })).toBeVisible();
    }
    await usage.click();
    await expectNoHorizontalOverflow(page, "面板打开时的概览");

    await summary.click();
    await expect(narration).toBeVisible();
    await expect(panel.getByText("浏览专辑")).toBeVisible();
    await expect(panel.getByText("2 张")).toBeVisible();

    await panel.getByRole("button", { name: "展开到整页" }).click();
    await expect(page).toHaveURL(/\/steward\/[0-9a-f-]{36}$/);
    await expect(panel).toBeHidden();
    await expect(page.getByRole("link").and(page.getByLabel("小蓝", { exact: true }))).toHaveAttribute("aria-current", "page");
    const conversation = page.getByRole("region", { name: "对话" });
    await expect(conversation.getByRole("table").getByRole("cell", { name: "柏林" })).toBeVisible();
    await page.reload();
    await conversation.getByRole("button", { name: /^上下文 \d+%/ }).click();
    const contextUsage = conversation.getByRole("group", { name: "上下文用量" });
    await expect(contextUsage.getByRole("term")).toHaveText(["已用", "上一轮输入（不含缓存）", "上一轮输出", "上一轮缓存读取", "上一轮缓存创建"]);
    await expect(contextUsage.getByRole("definition")).toHaveText([/^4\.8K \/ /, "1.2K", "500", "2.4K（命中 50%）", "1.2K"]);
    await expect(page.getByRole("navigation", { name: "对话" }).getByRole("link", { name: /贝九有几版/ })).toHaveAttribute("aria-current", "page");
    await expectNoHorizontalOverflow(page, "整页对话");
  });

  test("1440px：拖宽卡片，刷新后恢复宽度", async ({ page, backend }) => {
    await page.setViewportSize({ width: 1440, height: 900 });
    await backend.start({ signedInAs: "curator" });
    await installStewardMock(page);
    await page.goto("/");
    await page.getByRole("button", { name: "小蓝", exact: true }).click();
    const separator = page.getByRole("separator", { name: "调整管家卡片宽度" });
    const dock = separator.locator("..");
    await expect(separator).toHaveAttribute("aria-valuenow", "390");
    await expect(dock).toHaveCSS("transform", "none");
    const handle = await separator.boundingBox();
    if (handle === null) throw new Error("拖宽把手未布局");
    const x = handle.x + handle.width / 2;
    const y = handle.y + handle.height / 2;
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x - 80, y, { steps: 4 });
    await page.mouse.up();
    await expect(separator).toHaveAttribute("aria-valuenow", "470");
    expect(await dock.evaluate((element) => element.getBoundingClientRect().width)).toBeCloseTo(470);
    await page.reload();
    await expect(separator).toHaveAttribute("aria-valuenow", "470");
    expect(await dock.evaluate((element) => element.getBoundingClientRect().width)).toBeCloseTo(470);
    await expectNoHorizontalOverflow(page, "拖宽后的管家卡片");
  });

  for (const width of [768, 1100, 1440]) {
    test(`${width}px：管家卡片浮在主内容右侧，内容仍可点击，Esc 收起并归还焦点`, async ({ page, backend }) => {
      await page.setViewportSize({ width, height: 900 });
      await page.emulateMedia({ reducedMotion: "reduce" });
      await backend.start({ signedInAs: "curator" });
      await installStewardMock(page);
      await page.goto("/");
      const overview = heading(page, "概览");
      await expect(overview).toBeVisible();

      const search = page.getByRole("combobox", { name: "搜索", exact: true });
      const nav = page.getByRole("navigation", { name: "主导航" });
      await expect(nav.getByRole("button", { name: "小蓝", exact: true })).toHaveCount(0);
      await page.keyboard.press("/");
      await expect(search).toBeFocused();

      const main = page.getByRole("main");
      const before = await main.boundingBox();
      const entry = page.getByRole("button", { name: "小蓝", exact: true });
      await entry.click();
      const panel = page.getByRole("complementary", { name: "小蓝" });
      const input = panel.getByRole("textbox", { name: "询问小蓝" });
      await expect(input).toBeFocused();
      await expect(entry).toHaveAttribute("aria-expanded", "true");
      const bounds = await panel.boundingBox();
      if (before === null || bounds === null) throw new Error("管家卡片与主内容区必须有边界");
      expect(await main.boundingBox()).toEqual(before);
      expect(bounds.x).toBeGreaterThan(before.x);
      expect(bounds.x + bounds.width).toBeLessThan(before.x + before.width);
      expect(bounds.y).toBeGreaterThanOrEqual(before.y);
      expect(bounds.y + bounds.height).toBeLessThanOrEqual(before.y + before.height);

      await overview.click({ position: { x: 8, y: 8 } });
      await expect(panel).toBeVisible();
      await input.click();
      await page.keyboard.press("Escape");
      await expect(panel).toBeHidden();
      await expect(entry).toHaveAttribute("aria-expanded", "false");
      await expect(entry).toBeFocused();
    });
  }

  for (const { width, height } of [{ width: 1440, height: 900 }, { width: 2560, height: 1440 }, { width: 3840, height: 2160 }]) {
    test(`${width}px：整页的标题、对话内容与输入框在同一列；空白新对话的介绍、输入框与建议居中成组`, async ({ page, backend }) => {
      await page.setViewportSize({ width, height });
      await backend.start({ signedInAs: "curator" });
      const mock = await installStewardMock(page);
      const seeded = seedConversation(mock, "上一次的对话", "上个月新加了哪些专辑？");
      await page.goto(`/steward/${seeded.id}`);
      const conversation = page.getByRole("region", { name: "对话" });
      const input = conversation.getByRole("textbox", { name: "回复小蓝" });
      await expect(conversation.getByText("上个月新加了哪些专辑？")).toBeVisible();
      await page.evaluate(() => document.fonts.ready);

      const boxOf = async (label: string, target: Locator) => {
        const box = await target.boundingBox();
        if (box === null) throw new Error(`${label}没有布局`);
        return box;
      };
      // 同时检查回合外层和实际渲染的正文、表格。
      const composerBox = input.locator("xpath=..");
      const region = await boxOf("对话区", conversation);
      const composer = await boxOf("输入框", composerBox);
      const header = await boxOf("标题行", conversation.getByRole("heading", { level: 1 }).locator("xpath=.."));
      const body = await boxOf("对话内容", conversation.locator("[data-wide] > div").filter({ hasText: "上个月新加了哪些专辑？" }).first());
      const answer = await boxOf("回复正文", conversation.getByRole("paragraph").filter({ hasText: "一共" }));
      const table = await boxOf("回复表格", conversation.getByRole("table"));
      for (const [label, box] of [["标题行", header], ["对话内容", body], ["回复正文", answer], ["回复表格", table]] as const) {
        expect(Math.abs(box.x - composer.x), `${label}与输入框左缘对齐（${box.x} 与 ${composer.x}）`).toBeLessThanOrEqual(1);
        expect(Math.abs(box.width - composer.width), `${label}与输入框同宽（${box.width} 与 ${composer.width}）`).toBeLessThanOrEqual(1);
      }
      const expectedWidth = width === 1440 ? 720 : region.width * 0.65;
      expect(Math.abs(composer.width - expectedWidth), `${width}px 的列宽（实际 ${composer.width}）`).toBeLessThanOrEqual(1);
      expect(Math.abs(composer.x - region.x - (region.x + region.width - composer.x - composer.width)), "这一列在对话区里居中").toBeLessThanOrEqual(1);
      await expectNoHorizontalOverflow(page, `整页对话 @${width}px`);

      // 空白新对话：同一列，这一组在对话区里上下居中，标题只给读屏。
      await page.getByRole("navigation", { name: "对话" }).getByRole("button", { name: "新对话" }).click();
      await expect(page).toHaveURL(/\/steward$/);
      const intro = await boxOf("介绍", conversation.locator("[data-steward-blank]"));
      const blankInput = await boxOf("空白对话的输入框", conversation.getByRole("textbox", { name: "询问小蓝" }).locator("xpath=.."));
      const suggestions = await boxOf("建议", conversation.getByRole("list", { name: "建议" }));
      for (const box of [intro, blankInput, suggestions]) {
        expect(Math.abs(box.x - composer.x)).toBeLessThanOrEqual(1);
        expect(Math.abs(box.width - composer.width)).toBeLessThanOrEqual(1);
      }
      expect(intro.y + intro.height).toBeLessThanOrEqual(blankInput.y);
      expect(blankInput.y + blankInput.height).toBeLessThanOrEqual(suggestions.y);
      const above = intro.y - region.y;
      const below = region.y + region.height - (suggestions.y + suggestions.height);
      expect(Math.abs(above - below), `上下留白相近（上 ${above}，下 ${below}）`).toBeLessThanOrEqual(48);
      const title = conversation.getByRole("heading", { level: 1, name: "新对话" });
      await expect(title).toHaveCount(1);
      expect((await boxOf("读屏标题", title.locator("xpath=.."))).width).toBeLessThanOrEqual(1);
      await expectNoHorizontalOverflow(page, `空白新对话 @${width}px`);
      await expectNoSeriousViolations(page, `空白新对话 @${width}px`);
    });
  }

  test("1920px：加载中、读取失败、对话不存在、正在打开最近的对话与底部的设置引导，都和标题行在同一列", async ({ page, backend }) => {
    await page.setViewportSize({ width: 1920, height: 1080 });
    await backend.start({ signedInAs: "curator" });
    // 已有对话，之后模型密钥要重新填写：对话还能看，输入框的位置换成设置引导。
    const mock = await installStewardMock(page, { settings: { key_needs_reentry: true } });
    const seeded = seedConversation(mock, "上一次的对话", "上个月新加了哪些专辑？");
    const conversation = page.getByRole("region", { name: "对话" });

    const expectInColumn = async (label: string, target: Locator) => {
      await expect(target, `${label}看得见`).toBeVisible();
      const box = await target.boundingBox();
      const header = await conversation.getByRole("heading", { level: 1 }).locator("xpath=..").boundingBox();
      const region = await conversation.boundingBox();
      if (box === null || header === null || region === null) throw new Error(`${label}没有布局`);
      expect(header.width, "标题行比对话区窄（收在一列里）").toBeLessThan(region.width - 100);
      expect(Math.abs(box.x - header.x), `${label}与标题行左缘对齐（${box.x} 与 ${header.x}）`).toBeLessThanOrEqual(1);
      expect(Math.abs(box.width - header.width), `${label}与标题行同宽（${box.width} 与 ${header.width}）`).toBeLessThanOrEqual(1);
    };

    // 读取会话先扣住，看加载中；放行后回答 500，看读取失败。
    let release = () => {};
    const held = new Promise<void>((resolve) => {
      release = resolve;
    });
    const detailPath = `**/api/v1/me/steward/conversations/${seeded.id}`;
    await page.route(detailPath, async (route) => {
      await held;
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: { code: "internal_error", message: "服务器内部错误" }, request_id: "e2e" }) });
    });
    await page.goto(`/steward/${seeded.id}`);
    await expectInColumn("加载中", conversation.getByRole("status").filter({ hasText: "正在加载对话…" }));
    release();
    await expectInColumn("读取失败", conversation.getByRole("alert").filter({ hasText: "无法加载对话" }));
    await page.unroute(detailPath);

    // 底部的设置引导：同一列，上面没有横贯全宽的分隔线。
    await page.reload();
    await expect(conversation.getByText("上个月新加了哪些专辑？")).toBeVisible();
    const guide = conversation.getByRole("heading", { level: 3, name: "密钥需要重新填写" }).locator("xpath=..");
    await expectInColumn("设置引导", guide);
    expect(await guide.locator("xpath=..").evaluate((element) => getComputedStyle(element).borderTopWidth), "设置引导上面没有分隔线").toBe("0px");

    await page.goto("/steward/00000000-0000-4000-8000-000000009999");
    await expectInColumn("对话不存在", conversation.getByRole("status").filter({ hasText: "此对话不存在或已被删除。" }));

    // 刷新后进入 /steward：等会话列表回来才知道最近的对话是哪一个。
    let releaseList = () => {};
    const listHeld = new Promise<void>((resolve) => {
      releaseList = resolve;
    });
    await page.route(/\/api\/v1\/me\/steward\/conversations(\?.*)?$/, async (route) => {
      await listHeld;
      await route.fallback();
    });
    await page.goto("/steward");
    await expectInColumn("正在打开最近的对话", conversation.getByRole("status").filter({ hasText: "正在打开最近的对话…" }));
    releaseList();
    await expect(page).toHaveURL(new RegExp(`/steward/${seeded.id}$`));
    await expectInColumn("设置引导（从最近的对话打开）", guide);
  });

  test("390px：从标签栏进入完成一次对话，再切换会话，没有横向滚动", async ({ page, backend }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await backend.start({ signedInAs: "listener" });
    const mock = await installStewardMock(page);
    seedConversation(mock, "上一次的对话", "上个月新加了哪些专辑？");
    await page.goto("/");
    await expect(heading(page, "概览")).toBeVisible();

    await tabBar(page).getByRole("link", { name: "小蓝", exact: true }).click();
    await expect(page).toHaveURL(/\/steward$/);
    const input = page.getByRole("textbox", { name: "询问小蓝" });
    await input.fill("贝九有几版？");
    await input.press("Enter");
    await expect(page).toHaveURL(/\/steward\/[0-9a-f-]{36}$/);
    await expect(page.getByText(/^查询 1 次，用时 .+$/)).toBeVisible();
    await expect(page.getByRole("table").getByRole("cell", { name: "拜罗伊特" })).toBeVisible();
    await expectNoHorizontalOverflow(page, "手机对话");

    await page.getByRole("button", { name: "全部对话" }).click();
    const list = page.getByRole("navigation", { name: "对话" });
    await expect(list.getByRole("link", { name: /贝九有几版/ })).toBeVisible();
    await expectNoHorizontalOverflow(page, "手机会话列表");
    await list.getByRole("link", { name: "上一次的对话" }).click();
    await expect(heading(page, "上一次的对话")).toBeVisible();
    await expect(page.getByText("上个月新加了哪些专辑？")).toBeVisible();
    await expectNoHorizontalOverflow(page, "切换后的手机对话");

    await page.getByRole("button", { name: "新对话" }).click();
    await expect(page).toHaveURL(/\/steward$/);
    await expect(page.getByRole("textbox", { name: "询问小蓝" })).toBeVisible();
  });

  test("运行中刷新页面：重新接回，回答接着显示，与之前的内容衔接、不重复（C10）", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    const mock = await installStewardMock(page, { background: true });
    await page.goto("/steward");
    const conversation = page.getByRole("region", { name: "对话" });
    const input = conversation.getByRole("textbox", { name: "询问小蓝" });
    await input.fill("贝九有几版？");
    await input.press("Enter");
    await expect(page).toHaveURL(/\/steward\/[0-9a-f-]{36}$/);
    await expect(conversation.getByText("我查一下。", { exact: true })).toBeVisible();
    await expect(conversation.getByRole("button", { name: "停止回答" })).toBeVisible();
    // 发消息的流没有 done 就断了：带着收到的最后一个序号马上重新接回（这里一直挂着，运行还没结束）。
    await expect.poll(() => mock.heldEvents.length).toBe(1);
    expect(mock.heldEvents[0]?.request().headers()["last-event-id"]).toBe("14");

    await page.reload();
    // 刷新后从头接回：回放整次运行（第一步的文字已合并）并结束；已落库的第一步不再显示一遍。
    await expect(conversation.getByRole("table").getByRole("cell", { name: "拜罗伊特" })).toBeVisible();
    const summary = conversation.getByText(/^查询 1 次，用时 .+$/);
    await expect(summary).toBeVisible();
    await expect(conversation.getByText("贝九有几版？", { exact: true })).toHaveCount(1);
    await expect(conversation.getByText("我查一下。", { exact: true })).toHaveCount(1);
    await expect(conversation.getByText("我查一下。", { exact: true })).toBeHidden();
    await summary.click();
    await expect(conversation.getByText("我查一下。", { exact: true })).toBeVisible();
    await expect(conversation.getByRole("table")).toHaveCount(1);
    await expect(conversation.getByRole("button", { name: "发送" })).toBeVisible();
    const attaches = mock.requests.filter((request) => request.method === "GET" && request.path.endsWith("/events"));
    expect(attaches).toHaveLength(2);
    expect(mock.requests.some((request) => request.method === "POST" && request.path.endsWith("/read"))).toBe(true);
    await expectNoHorizontalOverflow(page, "接回后的整页对话");
    for (const route of mock.heldEvents) await route.abort().catch(() => undefined);
  });

  for (const width of [1440, 390]) {
    test(`${width}px：首次配置用键盘完成两步，之后是连接卡；各步与三个标签页都没有横向溢出`, async ({ page, backend }) => {
      await page.setViewportSize({ width, height: 900 });
      await backend.start({ signedInAs: "curator" });
      const mock = await installStewardMock(page, { settings: { endpoint: "", key_saved: false, key_last_four: "", model: "", protocol: "", probe_result: null, probed_at: null } });
      await page.goto("/settings/agent");
      const setup = page.getByRole("region", { name: "设置模型" });
      await expect(setup.getByRole("heading", { level: 3, name: "连接模型服务" })).toBeVisible();
      await expectNoHorizontalOverflow(page, `首次配置第一步 ${width}`);

      await setup.getByLabel("接口地址").fill("https://api.example.com");
      await setup.getByLabel("接口地址").press("Tab");
      await page.keyboard.type("sk-synthetic-secret");
      await page.keyboard.press("Enter");
      const picker = setup.getByRole("combobox", { name: "对话模型" });
      await expect(picker).toBeFocused();
      await expect(setup.getByRole("heading", { level: 3, name: "https://api.example.com" })).toBeVisible();
      await expectNoHorizontalOverflow(page, `首次配置第二步 ${width}`);
      await page.keyboard.press("Enter");

      const connection = page.getByRole("region", { name: "连接" });
      await expect(connection.getByText("已连接")).toBeVisible();
      await expect(connection.getByText("密钥末四位 cret")).toBeVisible();
      const probes = mock.requests.filter((request) => request.method === "POST" && request.path.endsWith("/settings/probe")).map((request) => request.body);
      expect(probes).toEqual([{ endpoint: "https://api.example.com", key: "sk-synthetic-secret", model: "" }, { model: "synthetic-model" }]);
      await expectNoHorizontalOverflow(page, `模型页 ${width}`);

      const tabs = page.getByRole("navigation", { name: "Agent" });
      await tabs.getByRole("link", { name: "对话" }).click();
      await expect(page).toHaveURL(/\?tab=chat$/);
      await expect(page.getByRole("textbox", { name: "助手名称" })).toBeVisible();
      await expectNoHorizontalOverflow(page, `对话页 ${width}`);
      await tabs.getByRole("link", { name: "MCP与访问" }).click();
      await expect(page).toHaveURL(/\?tab=access$/);
      await expect(page.getByRole("heading", { level: 2, name: "访问令牌" })).toBeVisible();
      await expectNoHorizontalOverflow(page, `访问页 ${width}`);
    });
  }

  test("旧地址 /settings/tokens 转到 /settings/agent 的访问标签页", async ({ page, backend }) => {
    await backend.start({ signedInAs: "curator" });
    await installStewardMock(page);
    await page.goto("/settings/tokens");
    await expect(page).toHaveURL(/\/settings\/agent\?tab=access$/);
    await expect(page.getByRole("navigation", { name: "Agent" }).getByRole("link", { name: "MCP与访问" })).toHaveAttribute("aria-current", "page");
    await expect(heading(page, "Agent")).toBeVisible();
    await expect(page.getByRole("heading", { level: 2, name: "访问令牌" })).toBeVisible();
  });
});
