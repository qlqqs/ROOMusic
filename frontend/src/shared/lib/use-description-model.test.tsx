import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { expect, it, vi } from "vitest";
import type { DescriptionModelDTO } from "../api/media-text";
import { useDescriptionModel } from "./use-description-model";

function statusOf(state: DescriptionModelDTO["state"]): DescriptionModelDTO {
  return { configured: true, can_start: state === "none", can_stop: false, state, queue: null, usage: { tool_calls: 0, tokens: 0, tool_call_limit: 8, token_limit: 40000 } };
}

function setup(fetch: () => DescriptionModelDTO, start: () => Promise<{ status: number; data: DescriptionModelDTO }>) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const wrapper = ({ children }: PropsWithChildren) => <QueryClientProvider client={client}>{children}</QueryClientProvider>;
  const onSettled = vi.fn();
  const onStartFailed = vi.fn();
  const hook = renderHook(
    () => useDescriptionModel({ queryKey: ["description-model", "x"], fetch: () => Promise.resolve({ status: 200, data: fetch() }), start, onSettled, onStartFailed }),
    { wrapper },
  );
  return { ...hook, client, onSettled, onStartFailed };
}

it("启动后换上返回的状态；从在写变成别的状态时通知页面重读介绍", async () => {
  let current = statusOf("none");
  const { result, client, onSettled } = setup(() => current, () => Promise.resolve({ status: 202, data: statusOf("running") }));
  await waitFor(() => expect(result.current.status?.state).toBe("none"));
  act(() => result.current.start());
  await waitFor(() => expect(result.current.status?.state).toBe("running"));
  expect(onSettled).not.toHaveBeenCalled();
  current = statusOf("none");
  await act(() => client.refetchQueries());
  await waitFor(() => expect(result.current.status?.state).toBe("none"));
  expect(onSettled).toHaveBeenCalledOnce();
});

it("一开始就不在排队时不通知", async () => {
  const { result, onSettled } = setup(() => statusOf("shelved"), () => Promise.reject(new Error("不会调用")));
  await waitFor(() => expect(result.current.status?.state).toBe("shelved"));
  expect(onSettled).not.toHaveBeenCalled();
});

it("启动失败交给调用方提示", async () => {
  const failure = new Error("409");
  const { result, onStartFailed } = setup(() => statusOf("none"), () => Promise.reject(failure));
  await waitFor(() => expect(result.current.status).not.toBeNull());
  act(() => result.current.start());
  await waitFor(() => expect(onStartFailed).toHaveBeenCalled());
  expect(onStartFailed.mock.calls[0]?.[0]).toBe(failure);
});
