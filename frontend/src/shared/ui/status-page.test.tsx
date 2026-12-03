import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { StatusBlock, StatusPage } from "./status-page";

it("StatusPage 显示一级标题、原因和返回链接，并设置文档标题", () => {
  render(<StatusPage icon={<svg data-testid="icon" />} title="页面不存在" description="请检查地址是否正确。" action={<a href="/">返回概览</a>} />);

  expect(screen.getAllByRole("heading", { level: 1 })).toEqual([screen.getByRole("heading", { name: "页面不存在" })]);
  expect(document.title).toBe("页面不存在 · ROOMusic");
  expect(screen.getByText("请检查地址是否正确。")).toBeTruthy();
  expect(screen.getByRole("link", { name: "返回概览" }).getAttribute("href")).toBe("/");
  expect(screen.getByTestId("icon").parentElement?.getAttribute("aria-hidden")).toBe("true");
});

it("StatusBlock 在卡片内保留原因的警告语义和可操作的重试按钮", async () => {
  const retry = vi.fn();
  render(<StatusBlock inCard icon={<svg />} title="暂时无法使用" description={<span role="alert">服务暂时不可用。</span>} action={<button type="button" onClick={retry}>重试</button>} />);

  expect(screen.getByRole("heading", { name: "暂时无法使用", level: 1 }).closest("[data-in-card]")).not.toBeNull();
  expect(screen.getByRole("alert").textContent).toBe("服务暂时不可用。");
  await userEvent.click(screen.getByRole("button", { name: "重试" }));
  expect(retry).toHaveBeenCalledOnce();
});
