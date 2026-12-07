import { afterEach, expect, it, vi } from "vitest";
import { deferred } from "../../test/deferred";
import { currentPageId, flushNow, record, recordSummary, setRecorderAuthenticated, startRecorder, stopRecorder, type DiagnosticEvent, type PageInfo } from "./recorder";

function recording() {
  const uploads: { page: PageInfo; events: DiagnosticEvent[] }[] = [];
  startRecorder({
    build: "index-test.js",
    environment: () => ({}),
    fetch: async (_url, init) => {
      uploads.push(JSON.parse(String(init?.body)));
      return new Response(null, { status: 204 });
    },
  });
  return { uploads, pageId: currentPageId() };
}

afterEach(() => {
  stopRecorder();
  sessionStorage.clear();
  history.replaceState(null, "", "/");
  vi.useRealTimers();
});

it("60 秒后按方法、归一请求路径与状态汇总，站内外请求均保留发生时的页面", async () => {
  vi.useFakeTimers();
  const { uploads } = recording();
  history.replaceState(null, "", "/library");
  setRecorderAuthenticated(true);
  function success(method: string, url: string, status: number, durationMs: number) {
    recordSummary({ method, url, status, durationMs, bytes: 10, outcome: "ok" });
  }
  success("GET", "/api/tracks/31?a=1", 200, 10);
  success("GET", "/api/tracks/32", 200, 20);
  success("HEAD", "/api/tracks/31", 200, 10);
  success("GET", "/api/tracks/31", 206, 5);
  success("GET", "https://static.example.test/media/44?x=1", 200, 3);
  history.replaceState(null, "", "/settings");
  await vi.advanceTimersByTimeAsync(59_999);
  expect(uploads).toEqual([]);
  await vi.advanceTimersByTimeAsync(1);
  const events = uploads.flatMap((batch) => batch.events);
  expect(events).toHaveLength(4);
  expect(events.every((e) => e.kind === "request_summary" && e.route === "/library")).toBe(true);
  expect(events).toEqual(expect.arrayContaining([
    expect.objectContaining({ status: 200, data: expect.objectContaining({ method: "GET", path: "/api/tracks/:id", count: 2, min_ms: 10, max_ms: 20, avg_ms: 15, bytes: 20 }) }),
    expect.objectContaining({ status: 200, data: expect.objectContaining({ method: "HEAD", count: 1 }) }),
    expect.objectContaining({ status: 206, data: expect.objectContaining({ method: "GET", count: 1 }) }),
    expect.objectContaining({ data: expect.objectContaining({ path: "https://static.example.test/media/:id", count: 1 }) }),
  ]));
});

it("登录前刷新标签页，登录后补传旧页缓存", async () => {
  const before = recording();
  record("error", { message: "合成错误" });
  window.dispatchEvent(new Event("pagehide"));
  expect(before.uploads).toEqual([]);
  expect(sessionStorage.getItem("roomusic.diagnostics.pending")).toContain("合成错误");
  stopRecorder();
  const after = recording();
  expect(after.uploads).toEqual([]);
  setRecorderAuthenticated(true);
  await vi.waitFor(() => expect(after.uploads).toHaveLength(1));
  expect(after.uploads[0]).toMatchObject({ page: { page_id: before.pageId, frontend_build: "index-test.js" }, events: [{ kind: "error", data: { message: "合成错误" } }] });
  expect(sessionStorage.getItem("roomusic.diagnostics.pending")).toBeNull();
});

it("切换账号后只发送新账号的记录", async () => {
  const { uploads } = recording();
  setRecorderAuthenticated(true);
  record("action", { name: "旧账号操作" });
  recordSummary({ method: "GET", url: "/api/old", status: 200, outcome: "ok", durationMs: 1, bytes: 1 });
  setRecorderAuthenticated(false);
  record("action", { name: "新账号操作" });
  setRecorderAuthenticated(true);
  await flushNow();
  expect(uploads.flatMap((batch) => batch.events)).toEqual([expect.objectContaining({ data: { name: "新账号操作" } })]);
});

it("退出时仍在上传的批次失败后也不会发给下一次登录", async () => {
  const pending = deferred<Response>();
  const upload = vi.fn<typeof self.fetch>().mockReturnValueOnce(pending.promise).mockResolvedValue(new Response(null, { status: 204 }));
  startRecorder({ build: "index-test.js", fetch: upload, environment: () => ({}) });
  record("action", { name: "账号甲" });
  setRecorderAuthenticated(true);
  expect(upload).toHaveBeenCalledTimes(1);
  setRecorderAuthenticated(false);
  pending.resolve(new Response(null, { status: 503 }));
  await new Promise<void>((resolve) => setTimeout(resolve, 0));
  record("action", { name: "账号乙" });
  setRecorderAuthenticated(true);
  await flushNow();
  const lastBody = String(upload.mock.calls.at(-1)?.[1]?.body);
  expect(lastBody).toContain("账号乙");
  expect(lastBody).not.toContain("账号甲");
});

it("按 UTF-8 字节限制事件与批次大小，并保留每条操作", async () => {
  const { uploads } = recording();
  const text = "曲".repeat(24 * 1024);
  for (let i = 0; i < 15; i++) record("action", { index: i, text });
  record("action", { index: 15, text: text + text });
  setRecorderAuthenticated(true);
  await vi.waitFor(() => expect(uploads.flatMap(({ events }) => events)).toHaveLength(16));
  const events = uploads.flatMap((batch) => batch.events);
  expect(events.map((event) => event.data.index)).toEqual(Array.from({ length: 16 }, (_, i) => i));
  expect(events[0]?.data.text).toBe(text);
  expect(events[15]?.data.truncated).toBe(true);
  for (const batch of uploads) expect(new Blob([JSON.stringify(batch)]).size).toBeLessThanOrEqual(1024 * 1024);
  for (const event of events) expect(new Blob([JSON.stringify(event.data)]).size).toBeLessThanOrEqual(96 * 1024);
});
