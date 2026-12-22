import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { expect, it, vi } from "vitest";
import { RunEnded } from "./run-ended";

// 设置链接需要路由；这里只看说明与链接文字，换成普通链接。
vi.mock("./settings-link", () => ({ AgentSettingsLink: ({ children }: { children: ReactNode }) => <a href="/settings/agent">{children}</a> }));

it("步数用完：上限写服务端给的值；没有时不写这一句", () => {
  const { rerender } = render(<RunEnded ended={{ kind: "done", end: { reason: "step_limit", step_limit: 30 } }} hasSteps canContinue busy={false} onContinue={() => undefined} />);
  expect(screen.getByText("单次回答最多请求模型 30 次。")).toBeTruthy();
  rerender(<RunEnded ended={{ kind: "done", end: { reason: "step_limit" } }} hasSteps canContinue busy={false} onContinue={() => undefined} />);
  expect(screen.queryByText(/最多请求模型/)).toBeNull();
  expect(screen.getByText("查询步数已用完，回答未完成")).toBeTruthy();
});

it("模型上下文不够：标题与“对话过长”区分，写服务端的说明，并能去模型设置", () => {
  const message = "模型上下文长度为 32768 token，管家至少需要约 36864 token。请调大模型服务的上下文长度，或换用上下文更大的模型。";
  render(<RunEnded ended={{ kind: "done", end: { reason: "context_too_small", message } }} hasSteps={false} canContinue={false} busy={false} onContinue={() => undefined} />);
  expect(screen.getByText("模型上下文长度不够")).toBeTruthy();
  expect(screen.queryByText(/对话过长/)).toBeNull();
  expect(screen.getByText(message)).toBeTruthy();
  expect(screen.getByRole("link", { name: "检查模型设置" })).toBeTruthy();
});

it("单项用量用完写明原因；不认识的结束原因不加说明；没有原因才是保存出错", () => {
  const ended = (reason?: "item_limit" | "other") => <RunEnded ended={{ kind: "done", end: reason === undefined ? {} : { reason } }} hasSteps={false} canContinue busy={false} onContinue={() => undefined} />;
  const { container, rerender } = render(ended("item_limit"));
  expect(screen.getByText("已达到单项用量上限")).toBeTruthy();
  expect(screen.queryByRole("button")).toBeNull();
  rerender(ended("other"));
  expect(container.textContent).toBe("");
  rerender(ended());
  expect(screen.getByText("保存对话时出错，本次回答未完成")).toBeTruthy();
});
