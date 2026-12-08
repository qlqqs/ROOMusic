import { resolve } from "node:path";
import type { Locator, Page } from "@playwright/test";
import { expect } from "./fixtures";

export const groupScreenshots = resolve(import.meta.dirname, "../../../temp/lan-device-shots");

export async function expectPanelFits(panel: Locator) {
  await expect(panel).toBeVisible();
  const bounds = await panel.evaluate((element) => {
    const { left, right } = element.getBoundingClientRect();
    return { left, right, width: innerWidth, overflow: element.scrollWidth - element.clientWidth };
  });
  expect(bounds.left).toBeGreaterThanOrEqual(0);
  expect(bounds.right).toBeLessThanOrEqual(bounds.width);
  expect(bounds.overflow, "对话框或列表内容不得横向溢出").toBeLessThanOrEqual(0);
}

/** 宽屏在播放栏里打开设备列表；窄屏先打开全屏播放器。返回放着“播放设备”按钮的区域。 */
export async function playerArea(page: Page, width: number): Promise<Locator> {
  const bar = page.getByRole("region", { name: "播放器", exact: true });
  await expect(bar.getByText("本机合成曲目", { exact: true })).toBeVisible();
  if (width !== 390) return bar;
  const fullscreen = page.getByRole("dialog").filter({ has: page.getByRole("button", { name: "收起全屏播放器", exact: true }) });
  await bar.getByRole("button", { name: "打开全屏播放器" }).click();
  await expect(fullscreen.locator(":scope > div").first()).toHaveCSS("transform", "none");
  return fullscreen;
}
