import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import { TurnUsage, usageLines } from "./turn-usage";

it("分别显示未缓存输入、输出、缓存读取和创建与上下文；未知的部分省略", () => {
  expect(usageLines({ input: 200_000, cached: 150_000, cacheWrite: 25_000, output: 3_000, reasoning: 1_200, lastInput: 136_000 }, 272_000)).toEqual([
    "输入 25K",
    "输出 3K（推理 1.2K）",
    "缓存读取 150K（命中 75%）",
    "缓存创建 25K",
    "上下文占用 50%",
  ]);
  expect(usageLines({ input: 5_000, cached: null, cacheWrite: null, output: null, reasoning: null, lastInput: null }, 272_000)).toEqual(["输入 5K"]);
});

it.each([
  { input: null, lines: ["缓存读取 800", "缓存创建 0"] },
  { input: 0, lines: ["输入 0", "缓存读取 800", "缓存创建 0"] },
])("总输入为 $input 时缓存读取没有命中率，已知的零仍显示", ({ input, lines }) => {
  expect(usageLines({ input, cached: 800, cacheWrite: 0, output: null, reasoning: null, lastInput: null }, 272_000)).toEqual(lines);
});

it("圆环按钮（读屏名“本轮用量”）点开三行、再点收起；用量全未知时不显示；上下文长度未知时按 272K 算", async () => {
  const { rerender } = render(<TurnUsage usage={[{ input: 136_000, output: 10, cached: null, cacheWrite: null, reasoning: null }]} contextLength={null} />);
  const button = screen.getByRole("button", { name: "本轮用量" });
  expect(button.querySelector("svg circle[stroke-dasharray]")).toBeTruthy();
  expect(screen.queryByText("上下文占用 50%")).toBeNull();
  await userEvent.click(button);
  expect(button.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("输入 136K")).toBeTruthy();
  expect(screen.getByText("输出 10")).toBeTruthy();
  expect(screen.getByText("上下文占用 50%")).toBeTruthy();
  await userEvent.click(button);
  expect(screen.queryByText("上下文占用 50%")).toBeNull();
  rerender(<TurnUsage usage={[{ input: null, output: null, cached: null, cacheWrite: null, reasoning: null }]} contextLength={1000} />);
  expect(screen.queryByRole("button", { name: "本轮用量" })).toBeNull();
});
