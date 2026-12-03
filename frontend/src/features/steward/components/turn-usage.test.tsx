import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import { formatTokens, TurnUsage, usageLines } from "./turn-usage";

it("计数一万以上用“万”、保留一位小数，以下直接写", () => {
  expect(formatTokens(9_999)).toBe("9999");
  expect(formatTokens(123_456)).toBe("12.3 万");
});

it("三行：输入与缓存命中率、输出与推理、上下文占用；未知的部分省略", () => {
  expect(usageLines({ input: 200_000, cached: 150_000, output: 3_000, reasoning: 1_200, lastInput: 136_000 }, 272_000)).toEqual([
    "输入 20.0 万（缓存命中 75%）",
    "输出 3000（推理 1200）",
    "上下文占用 50%",
  ]);
  expect(usageLines({ input: 5_000, cached: null, output: null, reasoning: null, lastInput: null }, 272_000)).toEqual(["输入 5000"]);
});

it("圆环按钮（读屏名“本轮用量”）点开三行、再点收起；用量全未知时不显示；上下文长度未知时按 27.2 万算", async () => {
  const { rerender } = render(<TurnUsage usage={[{ input: 136_000, output: 10, cached: null, reasoning: null }]} contextLength={null} />);
  const button = screen.getByRole("button", { name: "本轮用量" });
  expect(button.querySelector("svg circle[stroke-dasharray]")).toBeTruthy();
  expect(screen.queryByText("上下文占用 50%")).toBeNull();
  await userEvent.click(button);
  expect(button.getAttribute("aria-expanded")).toBe("true");
  expect(screen.getByText("输入 13.6 万")).toBeTruthy();
  expect(screen.getByText("输出 10")).toBeTruthy();
  expect(screen.getByText("上下文占用 50%")).toBeTruthy();
  await userEvent.click(button);
  expect(screen.queryByText("上下文占用 50%")).toBeNull();
  rerender(<TurnUsage usage={[{ input: null, output: null, cached: null, reasoning: null }]} contextLength={1000} />);
  expect(screen.queryByRole("button", { name: "本轮用量" })).toBeNull();
});
