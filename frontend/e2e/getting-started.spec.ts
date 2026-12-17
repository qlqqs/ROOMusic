import { sampleBody } from "../src/test/api-samples";
import { expectMinimumFontSize, expectNoHorizontalOverflow, expectNoSeriousViolations } from "./support/checks";
import { expect, test } from "./support/fixtures";
import type { Page } from "@playwright/test";

/** 管理员本人的管家设置：没接上模型（新装状态）。 */
async function stewardNotConfigured(page: Page) {
  await page.route("**/api/v1/me/steward/settings", (route) => route.fulfill({ status: 200, contentType: "application/json", body: JSON.stringify(sampleBody("steward/settings-empty")) }));
}

for (const width of [375, 768, 1280]) {
  test(`新装管理员在 ${width}px 看到“开始使用”清单，没有溢出`, async ({ page, backend }) => {
    const mock = await backend.start({ signedInAs: "curator" });
    mock.roots = [];
    await stewardNotConfigured(page);
    await page.emulateMedia({ colorScheme: width === 768 ? "dark" : "light" });
    await page.setViewportSize({ width, height: 900 });
    await page.goto("/");
    const list = page.getByRole("region", { name: "开始使用" });
    await expect(list.getByText("还差 2 步")).toBeVisible();
    await expect(list.getByRole("link", { name: "添加目录" })).toBeVisible();
    await expect(list.getByRole("list", { name: "可选的设置" })).toBeVisible();
    await expectNoHorizontalOverflow(page, "开始使用清单");
    await expectMinimumFontSize(page, "开始使用清单");
    await expectNoSeriousViolations(page, "开始使用清单");
  });
}

test("收起后刷新仍是收起的；“添加目录”进入目录与扫描", async ({ page, backend }) => {
  const mock = await backend.start({ signedInAs: "curator" });
  mock.roots = [];
  await stewardNotConfigured(page);
  await page.goto("/");
  const list = page.getByRole("region", { name: "开始使用" });
  await list.getByRole("button", { name: "收起开始使用" }).click();
  await expect(list.getByRole("list", { name: "开始使用的步骤" })).toBeHidden();
  await page.reload();
  await expect(list.getByRole("button", { name: "展开开始使用" })).toBeVisible();
  await expect(list.getByText("还差 2 步")).toBeVisible();
  await list.getByRole("button", { name: "展开开始使用" }).click();
  await list.getByRole("link", { name: "添加目录" }).click();
  await expect(page).toHaveURL(/\/settings\/library$/);
});
