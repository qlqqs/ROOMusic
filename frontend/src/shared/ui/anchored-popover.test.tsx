import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useRef, useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { AnchoredPopover } from "./anchored-popover";

describe("AnchoredPopover", () => {
  it("打开时焦点进入，Esc 请求关闭，关闭后焦点回到触发按钮", async () => {
    const onClose = vi.fn();

    function Harness() {
      const [anchor, setAnchor] = useState<DOMRect | null>(null);
      const initialFocus = useRef<HTMLButtonElement>(null);
      return (
        <>
          <button type="button" onClick={(event) => setAnchor(event.currentTarget.getBoundingClientRect())}>
            打开设备选择
          </button>
          <AnchoredPopover
            anchor={anchor}
            titleId="device-title"
            width={300}
            initialFocus={initialFocus}
            onClose={() => {
              onClose();
              setAnchor(null);
            }}
          >
            <h2 id="device-title">播放设备</h2>
            <button type="button" ref={initialFocus}>此浏览器</button>
          </AnchoredPopover>
        </>
      );
    }

    render(<Harness />);
    const trigger = screen.getByRole("button", { name: "打开设备选择" });
    await userEvent.click(trigger);
    const popover = screen.getByRole("dialog", { name: "播放设备" });
    expect(document.activeElement).toBe(within(popover).getByRole("button", { name: "此浏览器" }));

    // jsdom 不会在按 Esc 时派发原生 dialog 的 cancel 事件。
    const cancel = new Event("cancel", { cancelable: true });
    fireEvent(popover, cancel);
    expect(cancel.defaultPrevented).toBe(true);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog", { name: "播放设备" })).toBeNull();
    expect(document.activeElement).toBe(trigger);
  });
});
