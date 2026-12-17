import type { Page } from "@playwright/test";
import { albumGroups } from "../src/test/catalog-data";
import { expectNoHorizontalOverflow, expectNoSeriousViolations } from "./support/checks";
import { expect, test } from "./support/fixtures";

// 界面语言：浏览器语言决定首屏语言（<html lang> 在首屏前写好）；头像菜单里切换后整页重载、刷新后保持；
// 英文界面在三种宽度、深浅两种配色下不横向溢出，axe 没有严重问题。

/** 在页面脚本运行前写好本机偏好（语言、配色），与用户在设置里选过一样。 */
async function preferences(page: Page, values: Record<string, string>) {
  await page.addInitScript((entries) => {
    for (const [key, value] of Object.entries(entries)) window.localStorage.setItem(key, value);
  }, values);
}

test.describe("浏览器语言为英文", () => {
  test.use({ locale: "en-US" });

  test("新设备打开登录页是英文，<html lang> 是 en", async ({ page, backend }) => {
    await backend.start();
    await page.goto("/login");
    await expect(page.getByRole("button", { name: "Sign in" })).toBeVisible();
    await expect(page.locator("html")).toHaveAttribute("lang", "en");
  });
});

test("浏览器语言为中文时登录页是中文，<html lang> 是 zh-CN", async ({ page, backend }) => {
  await backend.start();
  await page.goto("/login");
  await expect(page.getByRole("button", { name: "登录" })).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
});

test("在头像菜单切换语言：整页换成英文、刷新后保持；选跟随浏览器回到中文", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  mock.groups = albumGroups(6, () => ({ artwork: true }));
  await page.setViewportSize({ width: 1280, height: 800 });
  await page.goto("/albums");
  await expect(page.getByRole("heading", { level: 1, name: "专辑" })).toBeVisible();

  await page.getByRole("button", { name: /^curator/ }).click();
  await page.getByRole("group", { name: "语言" }).getByRole("menuitemradio", { name: "English" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Albums" })).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("lang", "en");

  await page.reload();
  await expect(page.getByRole("heading", { level: 1, name: "Albums" })).toBeVisible();

  await page.getByRole("button", { name: /^curator/ }).click();
  const language = page.getByRole("group", { name: "Language" });
  await expect(language.getByRole("menuitemradio", { name: "English" })).toHaveAttribute("aria-checked", "true");
  await language.getByRole("menuitemradio", { name: "Use browser language" }).click();
  await expect(page.getByRole("heading", { level: 1, name: "专辑" })).toBeVisible();
  await expect(page.locator("html")).toHaveAttribute("lang", "zh-CN");
});

/** 英文界面要检查的页面：外壳与几类主要页面（列表、个人、设置、待处理、操作记录）。 */
const pages = ["/", "/albums", "/songs", "/me", "/inbox", "/settings/library", "/settings/operations", "/settings/about"] as const;

for (const scheme of ["light", "dark"] as const) {
  test(`英文界面（${scheme === "light" ? "浅色" : "深色"}）：375、768、1280 下不横向溢出，axe 无严重问题`, async ({ page, backend }) => {
    test.slow();
    const mock = await backend.start({ signedInAs: "curator" });
    mock.groups = albumGroups(12, () => ({ artwork: true }));
    await preferences(page, { "roomusic:locale": "en", "roomusic:color-scheme": scheme });
    for (const width of [375, 768, 1280] as const) {
      await page.setViewportSize({ width, height: 800 });
      for (const path of pages) {
        await page.goto(path);
        await expect(page.locator("html")).toHaveAttribute("lang", "en");
        await expect(page.locator("main h1").first()).toBeVisible();
        if (path === "/songs") {
          await expect(page.getByRole("heading", { level: 1, name: "Songs", exact: true })).toBeVisible();
          await expect(page.getByRole("table", { name: "Songs" }).getByRole("rowheader", { name: "First Light" })).toHaveCount(2);
          await expect(page.getByText("2 songs", { exact: true })).toBeVisible();
        }
        await page.waitForLoadState("networkidle");
        const label = `${path} @ ${width}px ${scheme}`;
        await expectNoHorizontalOverflow(page, label);
        await expectNoSeriousViolations(page, label);
      }
    }
  });
}
