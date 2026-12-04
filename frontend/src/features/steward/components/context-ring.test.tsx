import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import type { StepUsage, Turn } from "../run/reduce";
import { ContextRing } from "./context-ring";

function turn(key: string, usage: StepUsage[]): Turn {
  return { key, userText: "查库存", texts: [], items: [], citations: [], usage, startedAt: null, endedAt: null };
}

it("采用最近有输入用量的回合，四舍五入到 80% 时圆环和读屏都警示，点开可读明细", async () => {
  const usage = { input: 790, cached: 395, cacheWrite: 100, output: 40, reasoning: 10 };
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
  expect(details.getAllByRole("term").map((label) => label.textContent)).toEqual(["已用", "上一轮输入（不含缓存）", "上一轮输出", "上一轮缓存读取", "上一轮缓存创建"]);
  expect(details.getAllByRole("definition").map((value) => value.textContent)).toEqual(["799 / 1K", "299", "40（推理 10）", "400（命中 50%）", "100"]);
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("group", { name: "上下文用量" })).toBeNull();
});

it("上一轮未报告缓存读取和创建时省略两行", async () => {
  render(<ContextRing turns={[turn("last", [{ input: 600, output: 40, cached: null, cacheWrite: null, reasoning: null }])]} contextLength={1000} />);
  await userEvent.click(screen.getByRole("button", { name: "上下文 60%" }));
  const details = within(screen.getByRole("group", { name: "上下文用量" }));
  expect(details.getAllByRole("term").map((label) => label.textContent)).toEqual(["已用", "上一轮输入（不含缓存）", "上一轮输出"]);
  expect(details.getAllByRole("definition").map((value) => value.textContent)).toEqual(["600 / 1K", "600", "40"]);
});

it("空白对话或用量未知时没有上下文圆环", () => {
  const { rerender } = render(<ContextRing turns={[]} contextLength={1000} />);
  expect(screen.queryByRole("button", { name: /^上下文/ })).toBeNull();
  rerender(<ContextRing turns={[turn("unknown", [{ input: null, output: null, cached: null, cacheWrite: null, reasoning: null }])]} contextLength={1000} />);
  expect(screen.queryByRole("button", { name: /^上下文/ })).toBeNull();
});
