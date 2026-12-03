import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { ApiError } from "../api";
import { QueryContent } from "./query-content";

it("读取失败时用 LoadFailure 占位，刷新失败时保留旧数据和行内错误", () => {
  const refetch = vi.fn();
  const error = new ApiError({ kind: "network", requestId: "query-content-test" });
  const renderQuery = (data: string | undefined) => (
    <QueryContent query={{ status: "error", data, error, refetch }} loading={<p>正在读取</p>}>
      {(value) => <p>{value}</p>}
    </QueryContent>
  );
  const { rerender } = render(renderQuery(undefined));
  expect(within(screen.getByRole("alert")).getByText("无法加载")).toBeTruthy();
  expect(screen.queryByText("正在读取")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "重试" }));
  expect(refetch).toHaveBeenCalledTimes(1);

  rerender(renderQuery("上次读到的播放列表"));
  const inline = within(screen.getByRole("alert"));
  expect(inline.queryByText("无法加载")).toBeNull();
  expect(inline.getByText("无法连接到服务器，请检查网络后重试。")).toBeTruthy();
  expect(screen.getByText("上次读到的播放列表")).toBeTruthy();
  fireEvent.click(inline.getByRole("button", { name: "重试" }));
  expect(refetch).toHaveBeenCalledTimes(2);
});
