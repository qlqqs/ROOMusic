import { render, renderHook, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { nextPending, useQueueKeys } from "./use-queue-keys";

const keys = ["a", "b", "c"];

describe("useQueueKeys", () => {
  it("J 从首项开始并向后，K 向前，到队列端点时停止", async () => {
    const user = userEvent.setup();
    const select = vi.fn();
    const { rerender } = renderHook(({ selected }: { selected?: string }) => useQueueKeys(keys, selected, select), { initialProps: {} });
    await user.keyboard("j");
    expect(select).toHaveBeenLastCalledWith("a");
    rerender({ selected: "a" });
    await user.keyboard("kj");
    expect(select.mock.calls).toEqual([["a"], ["b"]]);
    rerender({ selected: "c" });
    await user.keyboard("jk");
    expect(select.mock.calls).toEqual([["a"], ["b"], ["b"]]);
  });

  it("输入文字和打开对话框时，J/K 不切换队列", async () => {
    const user = userEvent.setup();
    const select = vi.fn();
    const view = render(<input aria-label="搜索" />);
    renderHook(() => useQueueKeys(keys, "b", select));
    const input = screen.getByRole<HTMLInputElement>("textbox", { name: "搜索" });
    await user.type(input, "jk");
    expect(input.value).toBe("jk");
    expect(select).not.toHaveBeenCalled();

    view.rerender(<dialog open aria-label="编辑"><button>取消</button></dialog>);
    await user.click(screen.getByRole("button", { name: "取消" }));
    await user.keyboard("jk");
    expect(select).not.toHaveBeenCalled();
  });
});

describe("nextPending", () => {
  const keyOf = (key: string) => key;
  const entries = [{ item: "a", done: false }, { item: "b", done: true }, { item: "c", done: false }];

  it("从当前项后找未处理的项，跳过已处理的项，到末尾后从头找", () => {
    expect(nextPending(entries, keyOf, undefined)).toBe("a");
    expect(nextPending(entries, keyOf, "a")).toBe("c");
    expect(nextPending(entries, keyOf, "c")).toBe("a");
  });

  it("没有其他待处理项时不返回下一项", () => {
    expect(nextPending(entries.slice(0, 2), keyOf, "a")).toBeUndefined();
    expect(nextPending(entries.slice(1, 2), keyOf, undefined)).toBeUndefined();
    expect(nextPending([], keyOf, undefined)).toBeUndefined();
  });
});
