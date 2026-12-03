import { expect, type Locator, type Page } from "@playwright/test";
import type { StewardMock } from "./steward";

export async function expectStewardHandoff(page: Page, entry: Locator, steward: StewardMock, prompt: string) {
  await expect(entry).toBeVisible();
  await entry.click();
  const panel = page.getByRole("complementary", { name: "管家" });
  const input = panel.getByRole("textbox", { name: "询问管家" });
  await expect(input).toHaveValue(prompt);
  expect(steward.requests.filter(({ method }) => method === "POST")).toEqual([]);
  return input;
}
