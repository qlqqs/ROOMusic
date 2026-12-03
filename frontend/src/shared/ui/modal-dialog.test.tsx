import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { createRef } from "react";
import { describe, expect, it, vi } from "vitest";
import { DialogHeader } from "./modal-dialog";

describe("DialogHeader", () => {
  it("给出关闭回调时，点击“关闭”调用该回调", async () => {
    const onClose = vi.fn();
    render(<DialogHeader titleId="dialog-title" title="修改发行" onClose={onClose} />);

    await userEvent.click(screen.getByRole("button", { name: "关闭" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("closeDisabled 停用关闭按钮", async () => {
    const onClose = vi.fn();
    render(<DialogHeader titleId="dialog-title" title="修改发行" onClose={onClose} closeDisabled />);

    const close = screen.getByRole("button", { name: "关闭" });
    expect(close).toHaveProperty("disabled", true);
    await userEvent.click(close);
    expect(onClose).not.toHaveBeenCalled();
  });

  it("没有关闭回调时不渲染关闭按钮", () => {
    render(<DialogHeader titleId="dialog-title" title="修改发行" />);

    expect(screen.queryByRole("button", { name: "关闭" })).toBeNull();
  });

  it("headingRef 指向可由程序聚焦的标题，标题不进入 Tab 顺序", () => {
    const headingRef = createRef<HTMLHeadingElement>();
    render(<DialogHeader titleId="dialog-title" title="修改发行" headingRef={headingRef} />);

    const heading = screen.getByRole("heading", { name: "修改发行", level: 2 });
    expect(heading.getAttribute("tabindex")).toBe("-1");
    expect(headingRef.current).toBe(heading);
    headingRef.current?.focus();
    expect(document.activeElement).toBe(heading);
  });
});
