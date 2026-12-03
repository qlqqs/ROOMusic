import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installFakeApi } from "../../../test/fake-api";
import { draftOf, getDockState, resetDock, saveDraft, setDockConversation, setDockOpen } from "../dock-store";
import { useStewardEntry } from "../hooks/use-steward-settings";
import { StewardHandoffButton } from "./handoff-button";

vi.mock("../hooks/use-steward-settings", () => ({ useStewardEntry: vi.fn() }));

const prompt = "处理元数据页待处理的问题（类别：归组）";
const ready = { available: true, configured: true, name: "管家", unread: 0 };

beforeEach(() => {
  vi.mocked(useStewardEntry).mockReturnValue(ready);
});

afterEach(() => {
  resetDock();
  setDockOpen(false);
});

it.each([
  { reason: "被关闭", availability: { available: false } },
  { reason: "没配置", availability: { configured: false } },
])("管家$reason时隐藏入口", ({ availability }) => {
  vi.mocked(useStewardEntry).mockReturnValue({ ...ready, ...availability });
  render(<StewardHandoffButton prompt={prompt} count={1} />);
  expect(screen.queryByRole("button", { name: "交给管家" })).toBeNull();
});

it.each([
  { count: 0, tooltip: "列表为空，没有需要处理的项" },
  { count: undefined, tooltip: "正在加载列表…" },
])("列表数量为 $count 时停用，悬停显示原因", async ({ count, tooltip }) => {
  const user = userEvent.setup();
  render(<StewardHandoffButton prompt={prompt} count={count} />);
  const button = screen.getByRole("button", { name: "交给管家", description: tooltip });
  expect(button.getAttribute("aria-disabled")).toBe("true");
  await user.hover(button);
  expect(await screen.findByText(tooltip, { selector: "[aria-hidden='true']" })).toBeTruthy();
  await user.click(button);
  expect(getDockState().open).toBe(false);
  expect(draftOf("new")).toBe("");
});

it("从已有对话切换到空白新对话并打开面板，只预填提示词且没有发出请求", async () => {
  const api = installFakeApi();
  setDockConversation("existing");
  saveDraft("existing", "原对话的草稿");
  render(<StewardHandoffButton prompt={prompt} count={1} />);

  await userEvent.click(screen.getByRole("button", { name: "交给管家" }));

  expect(getDockState()).toMatchObject({ conversationId: null, blankIntent: true, open: true });
  expect(draftOf("new")).toBe(prompt);
  expect(draftOf("existing")).toBe("原对话的草稿");
  expect(api.requests).toEqual([]);
});
