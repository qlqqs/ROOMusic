import { afterEach, expect, it, vi } from "vitest";
import { installNetwork } from "./network";
import { flushNow, recentEvents, startRecorder, stopRecorder } from "./recorder";

let uninstall: (() => void) | undefined;
afterEach(() => { uninstall?.(); stopRecorder(); });

it.each([
  ["/api/status", 400, "application/json", "request"],
  ["/assets/error", 502, "text/plain", "request"],
  ["/api/status", 200, "text/html", "request_summary"],
  ["/api/status", 200, "application/problem+json", "request_summary"],
  ["/api/events", 200, "text/event-stream", "stream"],
  ["/api/track", 200, "audio/flac", "request_summary"],
  ["/api/cover", 200, "image/jpeg", "request_summary"],
  ["/api/download", 200, "application/octet-stream", "request_summary"],
  ["/index.html", 200, "text/html", "request_summary"],
] as const)("%s %i %s 记录为 %s", async (url, status, type, kind) => {
  const text = "<html>合成代理响应</html>" + "a".repeat(70_000);
  vi.stubGlobal("fetch", async () => new Response(text, { status, headers: { "Content-Type": type, "X-Proxy": "synthetic", "Set-Cookie": "test=sample" } }));
  startRecorder({ build: "index-test.js", fetch: vi.fn(), environment: () => ({}) });
  uninstall = installNetwork({ skip: () => false, onFrontendHeader: () => {} }).uninstall;
  const response = await self.fetch(url);
  expect(await response.text()).toBe(text);
  await flushNow();
  await vi.waitFor(() => expect(recentEvents().some((e) => e.kind === kind)).toBe(true));
  const failures = recentEvents().filter((e) => e.kind === "request");
  if (kind === "request") {
    expect(failures).toHaveLength(1);
    expect(failures[0]?.data.response_headers).toEqual({ "content-type": type, "x-proxy": "synthetic" });
    // 上限按 UTF-8 字节计（中文前缀每字 3 字节），截断点落在 ASCII 部分。
    expect(failures[0]?.data.response_body).toMatchObject({ text: new TextDecoder().decode(new TextEncoder().encode(text).subarray(0, 64 * 1024)), truncated: true });
  } else {
    expect(failures).toHaveLength(0);
  }
});
