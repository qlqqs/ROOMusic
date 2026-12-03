import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { deferred } from "../../test/deferred";
import { ApiError } from "../api";
import { LoadFailure, QueryFailure } from "./load-failure";

const error = new ApiError({ kind: "network", requestId: "load-failure-test" });
const message = "无法连接到服务器，请检查网络后重试。";

it("用 alert 显示默认标题、失败文案和复制请求 ID 的入口", () => {
  const onRetry = vi.fn();
  render(<LoadFailure error={error} onRetry={onRetry} />);

  const alert = within(screen.getByRole("alert"));
  expect(alert.getByText("没有读到")).toBeTruthy();
  expect(alert.getByText(message)).toBeTruthy();
  expect(alert.getByRole("button", { name: "复制错误编号" })).toBeTruthy();
  fireEvent.click(alert.getByRole("button", { name: "重试" }));
  expect(onRetry).toHaveBeenCalledTimes(1);
});

it("重试返回 Promise 时，按钮在完成前保持 aria-busy", async () => {
  const retry = deferred<void>();
  const onRetry = vi.fn(() => retry.promise);
  render(<LoadFailure error={error} title="没有读到播放列表" onRetry={onRetry} />);

  const alert = within(screen.getByRole("alert"));
  expect(alert.getByText("没有读到播放列表")).toBeTruthy();
  const button = alert.getByRole("button", { name: "重试" });
  fireEvent.click(button);
  expect(button.getAttribute("aria-busy")).toBe("true");
  fireEvent.click(button);
  expect(onRetry).toHaveBeenCalledTimes(1);

  await act(async () => retry.resolve(undefined));
  expect(button.hasAttribute("aria-busy")).toBe(false);
});

it("QueryFailure 没有数据时显示 LoadFailure，有旧数据时切换到带重试的行内提示", () => {
  const refetch = vi.fn();
  const { rerender } = render(<QueryFailure query={{ data: undefined, error, refetch }} />);

  expect(within(screen.getByRole("alert")).getByText("没有读到")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "重试" }));
  expect(refetch).toHaveBeenCalledTimes(1);

  rerender(<QueryFailure query={{ data: [], error, refetch }} />);
  const inline = within(screen.getByRole("alert"));
  expect(inline.queryByText("没有读到")).toBeNull();
  expect(inline.getByText(message)).toBeTruthy();
  fireEvent.click(inline.getByRole("button", { name: "重试" }));
  expect(refetch).toHaveBeenCalledTimes(2);
});
