import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { DetailPlaceholder } from "./detail-placeholder";

it("详情占位显示选取提示，装饰图标不会被读屏读出", () => {
  render(<DetailPlaceholder icon={<svg role="img" aria-label="发行" />}>从列表中选择一个发行。</DetailPlaceholder>);

  expect(screen.getByText("从列表中选择一个发行。")).toBeTruthy();
  expect(screen.queryByRole("img", { name: "发行" })).toBeNull();
});
