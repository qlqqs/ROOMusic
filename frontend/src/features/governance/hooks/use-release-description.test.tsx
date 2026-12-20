import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook, waitFor } from "@testing-library/react";
import type { PropsWithChildren } from "react";
import { afterEach, expect, it, vi } from "vitest";
import { ToastProvider } from "../../../shared/ui";
import { useReleaseDescription } from "./use-release-description";

vi.mock("../../auth", async (importOriginal) => {
  const scope = { generation: 1, isCurrent: () => true };
  return { ...await importOriginal<typeof import("../../auth")>(), useViewerScope: () => scope };
});

const releaseId = "00000000-0000-4000-8000-000000000001";
const revision = 12;
const path = `/api/v1/releases/${releaseId}/description`;

function setup() {
  const fetch = vi.fn<typeof globalThis.fetch>().mockImplementation(async () => Response.json({
    release_id: releaseId,
    operation_id: "00000000-0000-4000-8000-000000000002",
    revision: revision + 1,
  }));
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: Infinity } } });
  const wrapper = ({ children }: PropsWithChildren) => (
    <QueryClientProvider client={client}><ToastProvider>{children}</ToastProvider></QueryClientProvider>
  );
  const hook = renderHook((props: { revision: number }) => useReleaseDescription({ releaseId, revision: props.revision }), {
    initialProps: { revision },
    wrapper,
  });
  return { ...hook, fetch };
}

afterEach(() => vi.unstubAllGlobals());

it("保存介绍时用 PUT 提交版本号、正文和选定的语言", async () => {
  const { fetch, result } = setup();
  const text = "English description 与中文";
  await act(async () => { expect(await result.current.save(text, "en")).toBe(true); });
  expect(fetch).toHaveBeenCalledExactlyOnceWith(path, expect.objectContaining({
    method: "PUT",
    body: JSON.stringify({ expected_revision: revision, text, lang: "en" }),
  }));
});

it("标记介绍有误时用 POST 提交版本号和正在显示的语言", async () => {
  const { fetch, result } = setup();
  act(() => result.current.reject("en"));
  expect(fetch).toHaveBeenCalledExactlyOnceWith(`${path}/reject`, expect.objectContaining({
    method: "POST",
    body: JSON.stringify({ expected_revision: revision, lang: "en" }),
  }));
  await waitFor(() => expect(result.current.hidden).toBe(false));
});

it("按语言发出 GET，缓存按语言和版本号区分", async () => {
  const { fetch, result, rerender } = setup();
  const description = {
    text: "Recorded in a synthetic studio.",
    lang: "en",
    source: "manual",
    source_url: null,
    license: null,
    license_url: null,
    citations: [],
  };
  fetch
    .mockResolvedValueOnce(Response.json({ description }))
    .mockResolvedValueOnce(Response.json({ description: null }))
    .mockResolvedValueOnce(Response.json({ description: { ...description, text: "Updated description." } }));

  expect(await result.current.load("en")).toBe(description.text);
  expect(await result.current.load("en")).toBe(description.text);
  expect(fetch).toHaveBeenCalledExactlyOnceWith(`${path}?lang=en`, expect.objectContaining({ method: "GET" }));

  expect(await result.current.load("zh")).toBeNull();
  expect(fetch).toHaveBeenNthCalledWith(2, `${path}?lang=zh`, expect.objectContaining({ method: "GET" }));

  rerender({ revision: revision + 1 });
  expect(await result.current.load("en")).toBe("Updated description.");
  expect(fetch).toHaveBeenNthCalledWith(3, `${path}?lang=en`, expect.objectContaining({ method: "GET" }));
  expect(fetch).toHaveBeenCalledTimes(3);
});
