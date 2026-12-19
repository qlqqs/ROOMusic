import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import type { DescriptionModelDTO } from "../../api/media-text";
import { ModelFillAction } from "./model-fill-action";

const LABEL = "模型补全：联网写一段带引用的介绍";

function statusOf(overrides: Partial<DescriptionModelDTO> = {}): DescriptionModelDTO {
  return { configured: true, can_start: true, can_stop: false, state: "none", queue: null, usage: { tool_calls: 0, tokens: 0, tool_call_limit: 8, token_limit: 40000 }, ...overrides };
}

it.each([
  ["读到之前", null],
  ["没配好模型或网页搜索", statusOf({ configured: false })],
  ["这一项不需要补", statusOf({ can_start: false })],
])("%s时不显示", (_name, status) => {
  const { container } = render(<ModelFillAction controls={{ status, start: vi.fn(), starting: false }} />);
  expect(container.innerHTML).toBe("");
});

it("可以补时点按钮排进模型补全", async () => {
  const start = vi.fn();
  render(<ModelFillAction controls={{ status: statusOf(), start, starting: false }} />);
  await userEvent.click(screen.getByRole("button", { name: LABEL }));
  expect(start).toHaveBeenCalledOnce();
  expect(screen.queryByRole("status")).toBeNull();
});

it("启动请求还没回来时按钮停用", async () => {
  const start = vi.fn();
  render(<ModelFillAction controls={{ status: statusOf(), start, starting: true }} />);
  const button = screen.getByRole("button", { name: LABEL });
  expect(button.getAttribute("aria-disabled")).toBe("true");
  await userEvent.click(button);
  expect(start).not.toHaveBeenCalled();
});

it.each([
  ["排队中写出位置", statusOf({ can_start: false, state: "queued", queue: { generation: 3, position: 2, total: 5 } }), "排队 2/5"],
  ["排队但不在本轮", statusOf({ can_start: false, state: "queued" }), "已排队"],
  ["在写", statusOf({ can_start: false, state: "running", queue: { generation: 3, position: 1, total: 5 } }), "模型正在写"],
  ["搁置", statusOf({ can_start: false, state: "shelved" }), "模型没找到可靠资料"],
])("%s", (_name, status, note) => {
  render(<ModelFillAction controls={{ status, start: vi.fn(), starting: false }} />);
  expect(screen.getByRole("status").textContent).toBe(note);
  expect(screen.getByRole("button", { name: LABEL }).getAttribute("aria-disabled")).toBe("true");
});
