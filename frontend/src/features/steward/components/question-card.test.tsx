import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { QuestionCard, questionOf, type Question } from "./question-card";

const question: Question = {
  question: "专辑年份采用哪一种？",
  options: [
    { label: "首发年份", description: "采用作品首次发行的年份" },
    { label: "当前版本年份", description: "采用当前版本标注的年份" },
  ],
  recommended: 1,
  reason: "方便和这一版的资料核对。",
};

it("按管家给的顺序编号，推荐标签与理由跟着推荐项，点击时发送选项文字", async () => {
  const onAnswer = vi.fn();
  render(<QuestionCard question={question} busy={false} answer={null} onAnswer={onAnswer} />);
  const [first, second] = screen.getAllByRole("button");
  expect(first?.textContent).toContain("1首发年份");
  expect(first?.textContent).not.toContain("推荐");
  expect(second?.textContent).toContain("2当前版本年份");
  expect(second?.textContent).toContain("推荐");
  expect(second?.textContent).toContain("采用当前版本标注的年份方便和这一版的资料核对。");
  expect(first?.textContent).not.toContain(question.reason);

  await userEvent.click(screen.getByRole("button", { name: /当前版本年份/ }));
  expect(onAnswer).toHaveBeenCalledExactlyOnceWith("当前版本年份");
});

it("省略推荐项时维持输入顺序，忙碌时不能回答", () => {
  const parsed = questionOf({ question: question.question, options: question.options });
  if (parsed === null) throw new Error("缺少有效问题");
  render(<QuestionCard question={parsed} busy answer={null} onAnswer={vi.fn()} />);
  const buttons = screen.getAllByRole("button");
  expect(buttons.map((button) => button.textContent)).toEqual(["1首发年份采用作品首次发行的年份", "2当前版本年份采用当前版本标注的年份"]);
  expect(screen.queryByText("推荐")).toBeNull();
  for (const button of buttons) expect(button).toHaveProperty("disabled", true);
});

it("回答是序号时标记对应的选项", () => {
  render(<QuestionCard question={question} busy={false} answer="2" onAnswer={vi.fn()} />);
  expect(screen.getByRole("button", { name: /当前版本年份/, pressed: true })).toBeTruthy();
  expect(screen.getByRole("button", { name: /首发年份/, pressed: false })).toBeTruthy();
});

it("回答后禁用所有选项，并标记与答案相同的选项", () => {
  render(<QuestionCard question={question} busy={false} answer="首发年份" onAnswer={vi.fn()} />);
  const chosen = screen.getByRole("button", { name: /首发年份/, pressed: true });
  const other = screen.getByRole("button", { name: /当前版本年份/, pressed: false });
  expect(within(chosen).getByLabelText("已选")).toBeTruthy();
  expect(within(other).queryByLabelText("已选")).toBeNull();
  expect(chosen).toHaveProperty("disabled", true);
  expect(other).toHaveProperty("disabled", true);
});

it.each([
  { options: question.options },
  { question: question.question },
  { question: question.question, options: [question.options[0]] },
  { question: question.question, options: [{ label: "首发年份" }, { description: "缺少选项名" }] },
])("缺少必填字段或有效选项不足两项时没有卡片", (input) => {
  expect(questionOf(input)).toBeNull();
});
