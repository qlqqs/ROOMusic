import { afterEach, expect, it, vi } from "vitest";
import { setSessionBoundary } from "../../../shared/api/request";
import { jsonResponse, stubFetch } from "../../../test/http";
import { openEventStream } from "./api";
import { EventStream, SseParser, type EventStreamDeps } from "./event-stream";

afterEach(() => {
  setSessionBoundary(null);
  vi.useRealTimers();
});

it("按分块解析事件流，忽略心跳并保留跨块、多行 data", () => {
  const parser = new SseParser();
  expect(parser.push(': ping\n\nevent: zone\nda')).toEqual([]);
  expect(parser.push('ta: {"zone":\ndata: {"revision":')).toEqual([]);
  expect(parser.push('2}}\n\nevent: device\ndata: {"device":{}}\n\n')).toEqual([
    { event: "zone", data: '{"zone":\n{"revision":2}}' },
    { event: "device", data: '{"device":{}}' },
  ]);
});

it("事件流 401 经会话边界携带请求代次通知，之后不再重连", async () => {
  vi.useFakeTimers();
  const onUnauthorized = vi.fn();
  const onEvent = vi.fn();
  const onConnection = vi.fn();
  setSessionBoundary({ currentGeneration: () => 42, onUnauthorized });
  const requests = stubFetch(() => jsonResponse(401, { error: { code: "unauthorized", message: "会话已失效" }, request_id: "zones-test" }));
  const events = new EventStream({ open: openEventStream, onEvent, onConnection });
  try {
    events.start();
    await vi.waitFor(() => expect(onUnauthorized).toHaveBeenCalledWith(42));
    await vi.advanceTimersByTimeAsync(60_000);
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
    expect(requests.map((request) => request.path)).toEqual(["/api/v1/me/playback/events"]);
    expect(onEvent).not.toHaveBeenCalled();
    expect(onConnection).not.toHaveBeenCalledWith(false);
  } finally {
    events.stop();
  }
});

const waitForAbort: EventStreamDeps["open"] = (_sessionId, signal) => new Promise((_resolve, reject) => {
  signal.addEventListener("abort", () => reject(signal.reason), { once: true });
});

it.each(["close", "error"] as const)("收到快照报 true，流 %s 后报 false 并重连", async (ending) => {
  vi.useFakeTimers();
  const responseBody = new TransformStream<Uint8Array, Uint8Array>();
  const writer = responseBody.writable.getWriter();
  const open = vi.fn(waitForAbort).mockResolvedValueOnce(new Response(responseBody.readable));
  const onConnection = vi.fn();
  const onEvent = vi.fn();
  const events = new EventStream({ open, onConnection, onEvent });

  try {
    events.start();
    const snapshot = { server_time: "2026-12-03T00:00:00Z", protocol: 1, devices: [], zones: [] };
    await writer.write(new TextEncoder().encode(`event: snapshot\ndata: ${JSON.stringify(snapshot)}\n\n`));
    expect(onConnection.mock.calls).toEqual([[true]]);
    expect(onEvent).toHaveBeenCalledWith(expect.objectContaining({ type: "snapshot" }), null);

    if (ending === "close") await writer.close();
    else await writer.abort(new Error("读取事件流失败"));
    await vi.advanceTimersByTimeAsync(999);
    expect(onConnection.mock.calls).toEqual([[true], [false]]);
    expect(open).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(open).toHaveBeenCalledTimes(2);
  } finally {
    events.stop();
  }
});

it("标签页隐藏满 30 秒时主动断开并报 true", async () => {
  vi.useFakeTimers();
  const visibilityEvents = new EventTarget();
  let hidden = false;
  const open = vi.fn(waitForAbort);
  const onConnection = vi.fn();
  const events = new EventStream({
    open,
    onEvent: vi.fn(),
    onConnection,
    visibility: {
      hidden: () => hidden,
      subscribe: (listener) => {
        visibilityEvents.addEventListener("visibilitychange", listener);
        return () => visibilityEvents.removeEventListener("visibilitychange", listener);
      },
    },
  });

  try {
    events.start();
    const signal = open.mock.calls[0]?.[1];
    expect(signal?.aborted).toBe(false);
    hidden = true;
    visibilityEvents.dispatchEvent(new Event("visibilitychange"));
    await vi.advanceTimersByTimeAsync(29_999);
    expect(signal?.aborted).toBe(false);
    expect(onConnection).not.toHaveBeenCalled();

    await vi.advanceTimersByTimeAsync(1);
    expect(signal?.aborted).toBe(true);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(onConnection.mock.calls).toEqual([[true]]);
    expect(open).toHaveBeenCalledTimes(1);
  } finally {
    events.stop();
  }
});
