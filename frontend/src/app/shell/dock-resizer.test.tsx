import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it } from "vitest";
import { setDockWidth, useDockState } from "../../features/steward";
import { DockResizer } from "./dock-resizer";

const widthKey = "roomusic.steward.dock-width";

afterEach(() => {
  setDockWidth(390);
  window.localStorage.removeItem(widthKey);
});

function ResizableDock() {
  return <DockResizer width={useDockState().width} />;
}

it("键盘按 10px 调宽窄，Home 和 End 跳到边界并保存", async () => {
  render(<ResizableDock />);
  const handle = screen.getByRole("separator", { name: "调整管家卡片宽度" });
  expect(handle.getAttribute("aria-orientation")).toBe("vertical");
  expect(handle.getAttribute("aria-valuemin")).toBe("360");
  expect(handle.getAttribute("aria-valuemax")).toBe("560");
  expect(handle.getAttribute("aria-valuenow")).toBe("390");
  const user = userEvent.setup();
  await user.tab();
  expect(document.activeElement).toBe(handle);
  for (const [keys, width] of [
    ["{ArrowLeft}", "400"],
    ["{ArrowRight}", "390"],
    ["{Home}", "360"],
    ["{ArrowRight}", "360"],
    ["{End}", "560"],
    ["{ArrowLeft}", "560"],
  ] as const) {
    await user.keyboard(keys);
    expect(handle.getAttribute("aria-valuenow")).toBe(width);
    expect(window.localStorage.getItem(widthKey)).toBe(width);
  }
});
