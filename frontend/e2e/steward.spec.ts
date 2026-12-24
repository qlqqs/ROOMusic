import { expectNoHorizontalOverflow } from "./support/checks";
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
