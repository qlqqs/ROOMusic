import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import type { StepUsage, Turn } from "../run/reduce";
import { ContextRing } from "./context-ring";

function turn(key: string, usage: StepUsage[]): Turn {
  return { key, userText: "查库存", texts: [], items: [], citations: [], usage, startedAt: null, endedAt: null };
}

it("采用最近有输入用量的回合，四舍五入到 80% 时圆环和读屏都警示，点开可读明细", async () => {
  const usage = { input: 790, cached: 395, output: 40, reasoning: 10 };
  const { rerender } = render(<ContextRing turns={[turn("old", [{ ...usage, input: 950 }]), turn("last", [usage]), turn("empty", [])]} contextLength={1000} />);
  const normal = screen.getByRole("button", { name: "上下文 79%" });
  expect(normal.querySelector("svg[data-high]")).toBeNull();
  expect(screen.queryByRole("group", { name: "上下文用量" })).toBeNull();

  rerender(<ContextRing turns={[turn("last", [{ ...usage, input: 799, cached: 400 }]), turn("empty", [])]} contextLength={1000} />);
  const warning = screen.getByRole("button", { name: "上下文 80%，即将用满" });
  expect(warning.querySelector("svg[data-high]")).toBeTruthy();
  const user = userEvent.setup();
  await user.click(warning);
  expect(warning.getAttribute("aria-expanded")).toBe("true");
  const details = within(screen.getByRole("group", { name: "上下文用量" }));
  expect(details.getAllByRole("term").map((label) => label.textContent)).toEqual(["已用", "上一轮输入", "上一轮输出"]);
  expect(details.getAllByRole("definition").map((value) => value.textContent)).toEqual(["799 / 1000", "799（缓存命中 50%）", "40（推理 10）"]);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("group", { name: "上下文用量" })).toBeNull();
});

it("空白对话或用量未知时没有上下文圆环", () => {
  const { rerender } = render(<ContextRing turns={[]} contextLength={1000} />);
  expect(screen.queryByRole("button", { name: /^上下文/ })).toBeNull();
  rerender(<ContextRing turns={[turn("unknown", [{ input: null, output: null, cached: null, reasoning: null }])]} contextLength={1000} />);
  expect(screen.queryByRole("button", { name: /^上下文/ })).toBeNull();
});
