import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { useEffect, type ReactNode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ToastButton, ToastProvider, ToastViewport, useToast, type Toaster } from "./toast";

let toaster: Toaster;

function Capture({ onReady }: { onReady: (value: Toaster) => void }) {
  const value = useToast();
  useEffect(() => onReady(value), [onReady, value]);
  return null;
}

function mount(top?: ReactNode) {
  render(
    <ToastProvider>
      <Capture
        onReady={(value) => {
          toaster = value;
        }}
      />
      <ToastViewport top={top} />
    </ToastProvider>,
  );
}

const show = (...args: Parameters<Toaster["show"]>) => act(() => void toaster.show(...args));
const advance = (ms: number) => act(() => void vi.advanceTimersByTime(ms));

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("顶部的短时提示", () => {
  it("没有短时提示时仍显示 top，添加提示后两者同时可见", () => {
    mount(<span>网络已断开</span>);
    const viewport = within(screen.getByRole("region", { name: "提示" }));
    expect(viewport.getByText("网络已断开")).toBeTruthy();
    expect(viewport.queryByRole("status")).toBeNull();

    show({ tone: "success", message: "已保存。" });
    expect(viewport.getByText("网络已断开")).toBeTruthy();
    expect(viewport.getByRole("status").textContent).toBe("已保存。");
  });

  it("成功 4 秒后消失；带下一步的停留 8 秒", () => {
    mount();
    show({ tone: "success", message: "已保存。" });
    show({ tone: "success", message: "已删除。", action: <button type="button">撤销</button> });
    advance(4000);
    expect(screen.queryByText("已保存。")).toBeNull();
    expect(screen.getByText("已删除。")).toBeTruthy();
    advance(4000);
    expect(screen.queryByText("已删除。")).toBeNull();
    expect(screen.queryByRole("region", { name: "提示" })).toBeNull();
  });

  it("失败不自动消失，用 role=alert，点关闭才收起", () => {
    mount();
    show({ tone: "error", title: "没有保存", message: "连接断了。" });
    advance(60_000);
    const alert = screen.getByRole("alert");
    expect(alert.textContent).toContain("没有保存");
    fireEvent.click(screen.getByRole("button", { name: "关闭提示" }));
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("鼠标停在上面时不走时间，移开后接着算剩下的", () => {
    mount();
    show({ tone: "success", message: "已保存。" });
    advance(3000);
    fireEvent.pointerEnter(screen.getByRole("status"));
    advance(10_000);
    expect(screen.getByText("已保存。")).toBeTruthy();
    fireEvent.pointerLeave(screen.getByRole("status"));
    advance(900);
    expect(screen.getByText("已保存。")).toBeTruthy();
    advance(200);
    expect(screen.queryByText("已保存。")).toBeNull();
  });

  it("最新的排在最前面；指针移到整摞上时所有提示都不走时间", () => {
    mount();
    show({ tone: "success", message: "较早。" });
    advance(2000);
    show({ tone: "info", message: "较新。" });
    const statuses = screen.getAllByRole("status");
    expect(statuses.map((node) => node.textContent)).toEqual(["较新。", "较早。"]);
    const region = screen.getByRole("region", { name: "提示" });
    fireEvent.pointerEnter(region);
    advance(10_000);
    expect(screen.getByText("较早。")).toBeTruthy();
    fireEvent.pointerLeave(region);
    advance(2100);
    expect(screen.queryByText("较早。")).toBeNull();
    expect(screen.getByText("较新。")).toBeTruthy();
  });

  it("同一 key 的新提示替换旧的并重新计时；最多同时三条", () => {
    mount();
    show({ key: "row", tone: "success", message: "第一次。" });
    advance(3000);
    show({ key: "row", tone: "success", message: "第二次。" });
    expect(screen.queryByText("第一次。")).toBeNull();
    advance(3000);
    expect(screen.getByText("第二次。")).toBeTruthy();
    for (const text of ["甲", "乙", "丙"]) show({ tone: "error", message: text });
    expect(screen.queryByText("第二次。")).toBeNull();
    expect(screen.getAllByRole("alert")).toHaveLength(3);
  });

  it("clear 关掉全部提示，包括不会自动消失的失败提示；之后新的提示照常显示", () => {
    mount();
    show({ tone: "success", message: "已保存。" });
    show({ tone: "error", message: "保存失败。" });
    act(() => toaster.clear());
    expect(screen.queryByText("已保存。")).toBeNull();
    expect(screen.queryByText("保存失败。")).toBeNull();
    expect(screen.queryByRole("region", { name: "提示" })).toBeNull();
    show({ tone: "success", message: "已删除。" });
    expect(screen.getByRole("status").textContent).toBe("已删除。");
  });

  it("提示里的按钮先关掉这条提示再做", () => {
    mount();
    const undo = vi.fn();
    show({ tone: "success", message: "已移除。", action: <ToastButton onClick={undo}>撤销</ToastButton> });
    fireEvent.click(screen.getByRole("button", { name: "撤销" }));
    expect(undo).toHaveBeenCalledTimes(1);
    expect(screen.queryByText("已移除。")).toBeNull();
  });
});
