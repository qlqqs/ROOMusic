import { afterEach, expect, it, vi } from "vitest";
import { handleProbeCommand, registerProbeSource, setProbeTransport } from "./probe";
import { deferred } from "../../test/deferred";
import * as screenshot from "./screenshot";
import { currentPageId, record, startRecorder, stopRecorder } from "./recorder";

const probeId = "10000000-0000-4000-8000-000000000001";
function pageFixture() {
  const upload = vi.fn<typeof self.fetch>().mockResolvedValue(new Response(null, { status: 204 }));
  startRecorder({ build: "index-test.js", fetch: upload, environment: () => ({}) });
  setProbeTransport(upload);
  return { upload, pageId: currentPageId() };
}

function resultPart(init: RequestInit | undefined): Blob {
  if (!(init?.body instanceof FormData)) throw new Error("缺少 multipart");
  const part = init.body.get("result");
  if (!(part instanceof Blob)) throw new Error("缺少 result 文件");
  return part;
}

function resultText(part: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result));
    reader.onerror = () => reject(reader.error);
    reader.readAsText(part);
  });
}

afterEach(() => {
  stopRecorder();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

it.each(["bad-id", "a".repeat(35), "-".repeat(36)])("忽略非法检查编号 %s", async (probe_id) => {
  const { upload } = pageFixture();
  const source = vi.fn(() => ({}));
  const unregister = registerProbeSource("cache", source);
  try {
    handleProbeCommand(JSON.stringify({ probe_id, checks: ["cache"] }));
    await new Promise<void>((resolve) => setTimeout(resolve, 0));
    expect(upload).not.toHaveBeenCalled();
    expect(source).not.toHaveBeenCalled();
  } finally {
    unregister();
  }
});

it.each([
  ["GET", "/api/status", null],
  ["HEAD", "/api/status?short=1", null],
  ["POST", "/api/status", "method_not_allowed"],
  ["GET", "//external.example.test/status", "path_not_allowed"],
  ["GET", "https://external.example.test/status", "path_not_allowed"],
  ["GET", "relative", "path_not_allowed"],
] as const)("检查 %s %s 的回传", async (method, path, error) => {
  const { upload, pageId } = pageFixture();
  const read = vi.fn<typeof self.fetch>().mockResolvedValue(new Response("合成响应", { status: 200 }));
  vi.stubGlobal("fetch", read);
  handleProbeCommand(JSON.stringify({ probe_id: probeId, checks: ["fetch", "unknown"], fetch: { method, path } }));
  await vi.waitFor(() => expect(upload).toHaveBeenCalledTimes(1));
  const [url, init] = upload.mock.calls[0] ?? [];
  expect(url).toBe(`/api/v1/diagnostics/probes/${probeId}/result`);
  expect(init).toMatchObject({ method: "POST", credentials: "same-origin" });
  const payload = JSON.parse(await resultText(resultPart(init)));
  expect(payload).toMatchObject({ page_id: pageId, results: { unknown: { error: "unsupported_check" } } });
  if (error) {
    expect(read).not.toHaveBeenCalled();
    expect(payload.results.fetch).toEqual({ error });
  } else {
    expect(read).toHaveBeenCalledWith(path, expect.objectContaining({ method, credentials: "same-origin" }));
    expect(payload.results.fetch).toMatchObject({ method, status: 200, path });
    if (method === "GET") expect(payload.results.fetch.body.text).toBe("合成响应");
    else expect(payload.results.fetch).not.toHaveProperty("body");
  }
});

it("总时限到达时标记被截断和未开始的检查，并在第 17 秒回传", async () => {
  const { upload } = pageFixture();
  const photo = deferred<Awaited<ReturnType<typeof screenshot.captureViewport>>>();
  const capture = vi.spyOn(screenshot, "captureViewport").mockReturnValue(photo.promise);
  const read = vi.fn<typeof self.fetch>().mockReturnValue(deferred<Response>().promise);
  vi.stubGlobal("fetch", read);
  const cache = vi.fn();
  const unregister = registerProbeSource("cache", cache);
  try {
    vi.useFakeTimers({ toFake: ["performance", "setTimeout", "clearTimeout"] });
    handleProbeCommand(JSON.stringify({ probe_id: probeId, checks: ["screenshot", "fetch", "cache"], fetch: { method: "GET", path: "/api/status" } }));
    await vi.dynamicImportSettled();
    expect(capture).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(12_000);
    photo.resolve({ blob: new Blob(["合成截图"]), width: 1, height: 1 });
    await vi.advanceTimersByTimeAsync(4_999);
    expect(read).toHaveBeenCalledOnce();
    expect(upload).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(upload).toHaveBeenCalledOnce();
    expect(cache).not.toHaveBeenCalled();
    vi.useRealTimers();
    const { results } = JSON.parse(await resultText(resultPart(upload.mock.calls[0]?.[1])));
    expect(results.screenshot).toMatchObject({ width: 1, height: 1 });
    expect(results.cache).toEqual({ error: "deadline" });
    expect(results.fetch).toEqual({ error: "deadline" });
  } finally {
    unregister();
  }
});

it("多项中文结果在 multipart 中合计不超过 1 MiB，保留各项检查结果", async () => {
  const { upload } = pageFixture();
  const text = "曲".repeat(90 * 1024);
  const removeCache = registerProbeSource("cache", () => ({ text }));
  const removePlayer = registerProbeSource("player", () => ({ text }));
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue(new Response(text)));
  try {
    for (let i = 0; i < 10; i++) record("action", { text: text.slice(0, 9 * 1024) });
    handleProbeCommand(JSON.stringify({ probe_id: probeId, checks: ["fetch", "cache", "player", "console"], fetch: { method: "GET", path: "/api/status" } }));
    await vi.waitFor(() => expect(upload).toHaveBeenCalledOnce());
    const part = resultPart(upload.mock.calls[0]?.[1]);
    expect(part.size).toBeLessThanOrEqual(1024 * 1024);
    const { results } = JSON.parse(await resultText(part));
    expect(Object.keys(results).sort()).toEqual(["cache", "console", "fetch", "player"]);
    expect(Object.values(results)).toContainEqual(expect.objectContaining({ truncated: true }));
  } finally {
    removeCache();
    removePlayer();
  }
});
