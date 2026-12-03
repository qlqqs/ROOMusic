import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { RunEnded } from "./run-ended";

it("步数用完：上限写服务端给的值；没有时不写这一句", () => {
  const { rerender } = render(<RunEnded ended={{ kind: "done", end: { reason: "step_limit", step_limit: 30 } }} hasSteps canContinue busy={false} onContinue={() => undefined} />);
  expect(screen.getByText("一次回答最多请求模型 30 次。")).toBeTruthy();
  rerender(<RunEnded ended={{ kind: "done", end: { reason: "step_limit" } }} hasSteps canContinue busy={false} onContinue={() => undefined} />);
  expect(screen.queryByText(/最多请求模型/)).toBeNull();
  expect(screen.getByText("查询步数用完了，回答还没有完成")).toBeTruthy();
});
