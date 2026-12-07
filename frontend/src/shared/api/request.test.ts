import { afterEach, describe, expect, it, vi } from "vitest";
import { recentEvents, startRecorder, stopRecorder } from "../diagnostics/recorder";
import { applyLocale } from "../i18n";
import { jsonResponse, stubFetch } from "../../test/http";
import { decode as d } from "./index";
import { ApiError, errorBodyOf, failureOf, type ApiFailure } from "./errors";
import { apiRequest, apiStream, apiUpload, probeServer, setConnectionReporter, setSessionBoundary } from "./request";

const decodeOk = d.defineDecoder(d.object({ ok: d.boolean() }));

async function failureFrom(promise: Promise<unknown>): Promise<ApiFailure> {
  try {
    await promise;
  } catch (error) {
    const failure = failureOf(error);
    if (failure !== null) return failure;
    throw error;
  }
  throw new Error("预期请求失败");
}

afterEach(() => {
  setConnectionReporter(null);
  setSessionBoundary(null);
  vi.restoreAllMocks();
});

describe("apiRequest 请求形态", () => {
  it("GET 同源、携带 Cookie、不用缓存，并带客户端请求 ID", async () => {
    const requests = stubFetch(() => jsonResponse(200, { ok: true }));
    const response = await apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeOk);

    expect(response).toEqual({ status: 200, data: { ok: true } });
    expect(requests).toHaveLength(1);
    const [request] = requests;
    expect(request?.path).toBe("/api/v1/auth/me");
    expect(request?.method).toBe("GET");
    expect(request?.headers.get("X-Request-ID")).toMatch(/^web-[0-9a-f]{16}$/);
    expect(request?.headers.get("Accept")).toBe("application/json");
    expect(request?.headers.get("X-ROOMusic-Locale")).toBe("zh-CN");
    expect(request?.headers.has("Content-Type")).toBe(false);
    expect(request?.body).toBeUndefined();
    expect(request?.init.credentials).toBe("same-origin");
    expect(request?.init.cache).toBe("no-store");
  });

  it("请求头带当前界面语言，后端据此选报错与说明的语言", async () => {
    const requests = stubFetch(() => jsonResponse(200, { ok: true }));
    applyLocale("en", "en");
    try {
      await apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeOk);
    } finally {
      applyLocale("system", "zh-CN");
    }
    expect(requests[0]?.headers.get("X-ROOMusic-Locale")).toBe("en");
  });

  it("POST 携带 JSON 请求体与幂等键", async () => {
    const requests = stubFetch(() => jsonResponse(201, { ok: true }));
    await apiRequest(
      { method: "POST", path: "/api/v1/library-roots", body: { path: "/music/a" }, idempotencyKey: "key-1" },
      decodeOk,
    );

    const [request] = requests;
    expect(request?.method).toBe("POST");
    expect(request?.headers.get("Content-Type")).toBe("application/json");
    expect(request?.headers.get("Idempotency-Key")).toBe("key-1");
    expect(request?.body).toEqual({ path: "/music/a" });
  });

  it("收藏 PUT 同源携带 Cookie，无请求体时不发送 JSON null 或 Content-Type", async () => {
    const requests = stubFetch(() => jsonResponse(200, { ok: true }));
    await apiRequest({ method: "PUT", path: "/api/v1/me/favorites/tracks/00000000-0000-4000-8000-000000000001" }, decodeOk);

    const [request] = requests;
    expect(request?.method).toBe("PUT");
    expect(request?.headers.has("Content-Type")).toBe(false);
    expect(request?.headers.has("Idempotency-Key")).toBe(false);
    expect(request?.body).toBeUndefined();
    expect(request?.init.body).toBeUndefined();
    expect(request?.init.credentials).toBe("same-origin");
    expect(request?.init.cache).toBe("no-store");
  });

  it("DELETE 同样同源携带 Cookie，不带请求体与 Content-Type，也不带幂等键", async () => {
    const requests = stubFetch(() => jsonResponse(200, { ok: true }));
    await apiRequest({ method: "DELETE", path: "/api/v1/me/plays" }, decodeOk);

    const [request] = requests;
    expect(request?.method).toBe("DELETE");
    expect(request?.path).toBe("/api/v1/me/plays");
    expect(request?.headers.has("Content-Type")).toBe(false);
    expect(request?.headers.has("Idempotency-Key")).toBe(false);
    expect(request?.body).toBeUndefined();
    expect(request?.init.credentials).toBe("same-origin");
    expect(request?.init.cache).toBe("no-store");
  });

  it("把成功响应的状态码交给解码器，状态码与响应体不符时按无效响应处理", async () => {
    const decodeByStatus = (input: unknown, status: number) => {
      const body = decodeOk(input);
      if (status !== 200) throw new d.DecodeError("$", `状态码 ${status} 不符`);
      return body;
    };
    stubFetch(() => jsonResponse(200, { ok: true }));
    expect((await apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeByStatus)).data).toEqual({ ok: true });
    stubFetch(() => jsonResponse(202, { ok: true }));
    expect(await failureFrom(apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeByStatus))).toMatchObject({ kind: "invalid_response", status: 202 });
  });

  it("返回状态码，让 201、202 与 200 的业务含义可区分", async () => {
    stubFetch(() => jsonResponse(202, { ok: true }));
    const response = await apiRequest({ method: "POST", path: "/api/v1/scans" }, decodeOk);
    expect(response.status).toBe(202);
  });

  it("把取消信号交给 fetch", async () => {
    const requests = stubFetch(() => jsonResponse(200, { ok: true }));
    const controller = new AbortController();
    await apiRequest({ method: "GET", path: "/api/v1/scans/active", signal: controller.signal }, decodeOk);
    expect(requests[0]?.signal).toBe(controller.signal);
  });
});

describe("apiRequest 后端错误", () => {
  it("把错误信封解码为 http 失败，保留状态、错误码、文案与请求 ID", async () => {
    stubFetch(() =>
      jsonResponse(409, { error: { code: "revision_conflict", message: "目录已变化" }, request_id: "web-server-echo" }),
    );
    const failure = await failureFrom(apiRequest({ method: "PATCH", path: "/api/v1/library-roots/x" }, decodeOk));
    expect(failure).toEqual({
      kind: "http",
      status: 409,
      code: "revision_conflict",
      message: "目录已变化",
      requestId: "web-server-echo",
    });
  });

  it("http 失败带着整个 JSON 响应体：错误信封旁边的字段（探测报告）交给调用方自己解码", async () => {
    const body = { error: { code: "egress_denied", message: "无法访问此服务地址。" }, request_id: "r", probe_result: { models: [] }, probed_at: "2026-01-01T00:00:00Z" };
    stubFetch(() => jsonResponse(403, body));
    const error = await apiRequest({ method: "POST", path: "/api/v1/me/steward/settings/probe" }, decodeOk).then(
      () => null,
      (caught: unknown) => caught,
    );
    expect(errorBodyOf(error)).toEqual(body);
    expect(errorBodyOf(new Error("x"))).toBeUndefined();
  });

  it("信封的 request_id 为空时回退到客户端请求 ID", async () => {
    stubFetch(() => jsonResponse(503, { error: { code: "database_unavailable", message: "服务暂时不可用。" }, request_id: "" }));
    const failure = await failureFrom(apiRequest({ method: "GET", path: "/api/v1/setup/status" }, decodeOk));
    expect(failure.kind === "http" && failure.requestId).toMatch(/^web-[0-9a-f]{16}$/);
  });
});

describe("apiRequest 无效响应", () => {
  const invalidCases: [string, () => Response][] = [
    ["HTML 回落页", () => new Response("<!doctype html>", { status: 200, headers: { "Content-Type": "text/html" } })],
    ["缺少 Content-Type 的响应", () => new Response('{"ok":true}', { status: 200 })],
    ["损坏的 JSON", () => new Response("{not json", { status: 200, headers: { "Content-Type": "application/json" } })],
    ["非 JSON 的错误响应", () => new Response("Internal Server Error", { status: 500, headers: { "Content-Type": "text/plain" } })],
    ["不合法的错误信封", () => jsonResponse(400, { error: "bad" })],
    ["decoder 拒绝的成功体", () => jsonResponse(200, { ok: "yes" })],
  ];

  it.each(invalidCases)("%s 归为 invalid_response 且不进入解码结果", async (_name, respond) => {
    stubFetch(respond);
    const failure = await failureFrom(apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeOk));
    expect(failure.kind).toBe("invalid_response");
    expect(failure.kind === "invalid_response" && failure.requestId).toMatch(/^web-[0-9a-f]{16}$/);
  });

  it("HTML 回落页记录一次 invalid_response，保留原因与至多 64 KiB 的正文开头", async () => {
    const html = "<html>" + "曲".repeat(22_000) + "</html>";
    const requests = stubFetch(() => new Response(html, { headers: { "Content-Type": "text/html" } }));
    startRecorder({ build: "index-test.js", environment: () => ({}), fetch: vi.fn() });
    try {
      const path = "/api/v1/setup/status";
      expect(await failureFrom(apiRequest({ method: "GET", path }, decodeOk))).toMatchObject({ kind: "invalid_response" });
      const events = recentEvents();
      expect(events).toHaveLength(1);
      expect(events[0]).toMatchObject({
        kind: "request", request_id: requests[0]?.headers.get("X-Request-ID"), status: 200,
        data: { outcome: "invalid_response", reason: "not_json_content_type", url: path, content_type: "text/html" },
      });
      const body = events[0]?.data.response_body;
      if (typeof body !== "object" || body === null || !("text" in body) || typeof body.text !== "string") throw new Error("缺少响应体文本");
      expect(body.text.startsWith("<html>曲")).toBe(true);
      expect(html.startsWith(body.text)).toBe(true);
      expect(new Blob([body.text]).size).toBeLessThanOrEqual(64 * 1024);
      expect(body).toMatchObject({ truncated: true });
    } finally {
      stopRecorder();
    }
  });

  it("invalid_response 记录收到的状态码", async () => {
    stubFetch(() => new Response("<html>", { status: 500, headers: { "Content-Type": "text/html" } }));
    const failure = await failureFrom(apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeOk));
    expect(failure).toMatchObject({ kind: "invalid_response", status: 500 });
  });

  it("202 受理且没有响应体时，解码器拿到 null", async () => {
    stubFetch(() => new Response(null, { status: 202, headers: { "Content-Length": "0" } }));
    await expect(apiRequest({ method: "POST", path: "/api/v1/admin/curation/repatrol" }, () => null)).resolves.toEqual({ status: 202, data: null });
  });

  it("接受带 charset 的 application/json", async () => {
    stubFetch(() => jsonResponse(200, { ok: true }, { "Content-Type": "application/json; charset=utf-8" }));
    await expect(apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeOk)).resolves.toMatchObject({ status: 200 });
  });
});

describe("apiRequest 网络失败与取消", () => {
  it("fetch 拒绝时归为 network，并带客户端请求 ID（写请求结果未知）", async () => {
    stubFetch(() => {
      throw new TypeError("Failed to fetch");
    });
    const failure = await failureFrom(apiRequest({ method: "POST", path: "/api/v1/users", body: {} }, decodeOk));
    expect(failure).toEqual({ kind: "network", requestId: expect.stringMatching(/^web-[0-9a-f]{16}$/) });
  });

  it("读取响应体中断时同样归为 network", async () => {
    stubFetch(() => {
      const response = jsonResponse(200, { ok: true });
      vi.spyOn(response, "text").mockRejectedValue(new TypeError("terminated"));
      return response;
    });
    const failure = await failureFrom(apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeOk));
    expect(failure.kind).toBe("network");
  });

  it("信号已取消时归为 aborted 而不是 network", async () => {
    const controller = new AbortController();
    stubFetch(() => {
      controller.abort();
      throw new DOMException("The operation was aborted.", "AbortError");
    });
    const failure = await failureFrom(
      apiRequest({ method: "GET", path: "/api/v1/auth/me", signal: controller.signal }, decodeOk),
    );
    expect(failure).toEqual({ kind: "aborted" });
  });

  it("抛出的是 ApiError，原始原因保存在 cause 中", async () => {
    const cause = new TypeError("Failed to fetch");
    stubFetch(() => {
      throw cause;
    });
    const error = await apiRequest({ method: "GET", path: "/api/v1/auth/me" }, decodeOk).catch((reason: unknown) => reason);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).cause).toBe(cause);
  });
});

describe("apiRequest 与会话边界", () => {
  const unauthorized = () =>
    jsonResponse(401, { error: { code: "unauthorized", message: "请先登录。" }, request_id: "r" });

  it("受保护请求得到 401 unauthorized 时，带上请求发出时的代次通知会话边界", async () => {
    let generation = 3;
    const onUnauthorized = vi.fn();
    setSessionBoundary({ currentGeneration: () => generation, onUnauthorized });
    stubFetch(() => {
      generation = 4; // 响应到达前会话已换代
      return unauthorized();
    });

    const failure = await failureFrom(apiRequest({ method: "GET", path: "/api/v1/users" }, decodeOk));
    expect(failure.kind === "http" && failure.status).toBe(401);
    expect(onUnauthorized).toHaveBeenCalledTimes(1);
    expect(onUnauthorized).toHaveBeenCalledWith(3);
  });

  it('session: "none" 的请求不通知会话边界', async () => {
    const onUnauthorized = vi.fn();
    setSessionBoundary({ currentGeneration: () => 1, onUnauthorized });
    stubFetch(unauthorized);
    await failureFrom(apiRequest({ method: "GET", path: "/api/v1/auth/me", session: "none" }, decodeOk));
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("登录失败的 401 invalid_credentials 不算会话失效", async () => {
    const onUnauthorized = vi.fn();
    setSessionBoundary({ currentGeneration: () => 1, onUnauthorized });
    stubFetch(() =>
      jsonResponse(401, { error: { code: "invalid_credentials", message: "用户名或密码错误。" }, request_id: "r" }),
    );
    await failureFrom(apiRequest({ method: "POST", path: "/api/v1/auth/login", body: {} }, decodeOk));
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("403 与其他状态不通知会话边界", async () => {
    const onUnauthorized = vi.fn();
    setSessionBoundary({ currentGeneration: () => 1, onUnauthorized });
    stubFetch(() => jsonResponse(403, { error: { code: "forbidden", message: "此操作需要管理员权限。" }, request_id: "r" }));
    await failureFrom(apiRequest({ method: "GET", path: "/api/v1/users" }, decodeOk));
    expect(onUnauthorized).not.toHaveBeenCalled();
  });

  it("没有注册会话边界时，401 仍作为 http 失败抛出", async () => {
    stubFetch(unauthorized);
    const failure = await failureFrom(apiRequest({ method: "GET", path: "/api/v1/users" }, decodeOk));
    expect(failure.kind).toBe("http");
  });
});

describe("apiStream（长响应）", () => {
  it("带 Last-Event-ID 头；204 原样返回给调用方，不当作失败", async () => {
    const requests = stubFetch(() => new Response(null, { status: 204 }));
    const response = await apiStream({ path: "/api/v1/me/steward/conversations/x/events", signal: new AbortController().signal, lastEventId: "42" });
    expect(response.status).toBe(204);
    expect(requests[0]?.headers.get("Last-Event-ID")).toBe("42");
    expect(requests[0]?.headers.get("Accept")).toBe("text/event-stream");
  });

  it("没有 lastEventId 时不带这个头；错误信封照常抛出", async () => {
    const requests = stubFetch(() => jsonResponse(404, { error: { code: "not_found", message: "不存在" }, request_id: "r" }));
    const failure = await failureFrom(apiStream({ path: "/api/v1/me/steward/conversations/x/events", signal: new AbortController().signal }));
    expect(failure).toMatchObject({ kind: "http", status: 404, code: "not_found" });
    expect(requests[0]?.headers.has("Last-Event-ID")).toBe(false);
  });
});

describe("离线时的请求", () => {
  it("非 GET 不发出、不上报连接状态，GET 照常发出", async () => {
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const requests = stubFetch(() => jsonResponse(200, { ok: true }));
    const report = vi.fn();
    setConnectionReporter(report);

    for (const method of ["POST", "PUT", "PATCH", "DELETE"] as const) {
      const failure = await failureFrom(apiRequest({ method, path: "/api/v1/scans" }, decodeOk));
      expect(failure).toMatchObject({ kind: "network", notSent: true });
    }
    expect(requests).toHaveLength(0);
    expect(report).not.toHaveBeenCalled();

    await expect(apiRequest({ method: "GET", path: "/api/v1/scans" }, decodeOk)).resolves.toMatchObject({ status: 200 });
    expect(requests.map(({ method }) => method)).toEqual(["GET"]);
    expect(report.mock.calls).toEqual([["ok"]]);
  });

  it("上传不调用 XHR send，也不上报连接状态", async () => {
    vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
    const send = vi.spyOn(XMLHttpRequest.prototype, "send").mockImplementation(() => undefined);
    const report = vi.fn();
    setConnectionReporter(report);

    const failure = await failureFrom(apiUpload({ path: "/api/v1/uploads", form: new FormData() }, decodeOk));
    expect(failure).toMatchObject({ kind: "network", notSent: true });
    expect(send).not.toHaveBeenCalled();
    expect(report).not.toHaveBeenCalled();
  });
});

describe.each([
  { name: "apiRequest", request: (signal: AbortSignal) => apiRequest({ method: "GET", path: "/api/v1/scans", signal }, decodeOk) },
  { name: "apiStream", request: (signal: AbortSignal) => apiStream({ path: "/api/v1/events", signal }) },
])("$name 的连接上报", ({ request }) => {
  it.each([200, 404])("收到 HTTP %i 上报 ok", async (status) => {
    stubFetch(() => jsonResponse(status, status === 200 ? { ok: true } : {
      error: { code: "test_error", message: "请求失败" }, request_id: "connection-test",
    }));
    const report = vi.fn();
    setConnectionReporter(report);
    const response = request(new AbortController().signal);

    if (status === 200) {
      await expect(response).resolves.toMatchObject({ status });
    } else {
      expect(await failureFrom(response)).toMatchObject({ kind: "http", status });
    }
    expect(report.mock.calls).toEqual([["ok"]]);
  });

  it("收到后端 JSON 503 错误信封时归为 http 并上报 ok", async () => {
    stubFetch(() => jsonResponse(503, {
      error: { code: "database_unavailable", message: "服务暂时不可用。" }, request_id: "backend-503",
    }));
    const report = vi.fn();
    setConnectionReporter(report);

    const failure = await failureFrom(request(new AbortController().signal));
    expect(failure).toMatchObject({ kind: "http", status: 503, code: "database_unavailable", requestId: "backend-503" });
    expect(report.mock.calls).toEqual([["ok"]]);
  });

  it.each([
    [502, "text/html", "<html>Bad Gateway</html>"],
    [503, "text/html", "<html>Service Unavailable</html>"],
    [504, "text/plain", "Gateway Timeout"],
  ])("收到非 JSON 网关响应 %i（%s）时归为 network 并上报 network", async (status, contentType, body) => {
    const requests = stubFetch(() => new Response(body, { status, headers: { "Content-Type": contentType } }));
    const report = vi.fn();
    setConnectionReporter(report);

    const failure = await failureFrom(request(new AbortController().signal));
    expect(requests[0]?.headers.get("X-Request-ID")).toMatch(/^web-[0-9a-f]{16}$/);
    expect(failure).toEqual({ kind: "network", requestId: requests[0]?.headers.get("X-Request-ID") });
    expect(report.mock.calls).toEqual([["network"]]);
  });

  it("fetch 网络失败时上报 network", async () => {
    stubFetch(() => { throw new TypeError("Failed to fetch"); });
    const report = vi.fn();
    setConnectionReporter(report);

    expect(await failureFrom(request(new AbortController().signal))).toMatchObject({ kind: "network" });
    expect(report.mock.calls).toEqual([["network"]]);
  });

  it("主动取消后不上报", async () => {
    const controller = new AbortController();
    stubFetch(({ signal }) => {
      controller.abort();
      signal?.throwIfAborted();
      return jsonResponse(200, { ok: true });
    });
    const report = vi.fn();
    setConnectionReporter(report);

    expect(await failureFrom(request(controller.signal))).toEqual({ kind: "aborted" });
    expect(report).not.toHaveBeenCalled();
  });
});

describe("apiUpload 的连接上报", () => {
  it("上传收到后端 JSON 503 错误信封时归为 http 并上报 ok", async () => {
    vi.spyOn(XMLHttpRequest.prototype, "send").mockImplementation(function (this: XMLHttpRequest) {
      vi.spyOn(this, "status", "get").mockReturnValue(503);
      vi.spyOn(this, "responseText", "get").mockReturnValue(JSON.stringify({
        error: { code: "test_error", message: "上传失败" }, request_id: "upload-test",
      }));
      vi.spyOn(this, "getResponseHeader").mockReturnValue("application/json");
      this.dispatchEvent(new Event("load"));
    });
    const report = vi.fn();
    setConnectionReporter(report);

    const failure = await failureFrom(apiUpload({ path: "/api/v1/uploads", form: new FormData() }, decodeOk));
    expect(failure).toMatchObject({ kind: "http", status: 503 });
    expect(report.mock.calls).toEqual([["ok"]]);
  });

  it("上传收到 HTML 网关错误页时归为 network 并上报 network", async () => {
    vi.spyOn(XMLHttpRequest.prototype, "send").mockImplementation(function (this: XMLHttpRequest) {
      vi.spyOn(this, "status", "get").mockReturnValue(503);
      vi.spyOn(this, "responseText", "get").mockReturnValue("<html>Service Unavailable</html>");
      vi.spyOn(this, "getResponseHeader").mockReturnValue("text/html");
      this.dispatchEvent(new Event("load"));
    });
    const report = vi.fn();
    setConnectionReporter(report);

    const failure = await failureFrom(apiUpload({ path: "/api/v1/uploads", form: new FormData() }, decodeOk));
    expect(failure).toEqual({ kind: "network", requestId: expect.stringMatching(/^web-[0-9a-f]{16}$/) });
    expect(report.mock.calls).toEqual([["network"]]);
  });

  it.each([
    { event: "error", kind: "network", reports: [["network"]] },
    { event: "abort", kind: "aborted", reports: [] },
  ])("上传触发 $event 后分类为 $kind", async ({ event, kind, reports }) => {
    vi.spyOn(XMLHttpRequest.prototype, "send").mockImplementation(function (this: XMLHttpRequest) {
      this.dispatchEvent(new Event(event));
    });
    const report = vi.fn();
    setConnectionReporter(report);

    const failure = await failureFrom(apiUpload({ path: "/api/v1/uploads", form: new FormData() }, decodeOk));
    expect(failure).toMatchObject({ kind });
    expect(report.mock.calls).toEqual(reports);
  });
});

describe("probeServer", () => {
  it.each([
    [200, "ready"],
    [503, "not_ready"],
  ])("GET /readyz 收到 JSON %i 时判定服务器可达", async (status, readiness) => {
    const requests = stubFetch(() => jsonResponse(status, { status: readiness }));

    await expect(probeServer()).resolves.toBe(true);
    expect(requests).toHaveLength(1);
    expect(requests[0]).toMatchObject({ method: "GET", path: "/readyz" });
  });

  it.each([
    [502, "text/html", "<html>Bad Gateway</html>"],
    [504, "text/plain", "Gateway Timeout"],
  ])("GET /readyz 收到非 JSON 网关响应 %i（%s）时判定服务器不可达", async (status, contentType, body) => {
    stubFetch(() => new Response(body, { status, headers: { "Content-Type": contentType } }));

    await expect(probeServer()).resolves.toBe(false);
  });

  it("fetch 抛错时判定服务器不可达", async () => {
    stubFetch(() => {
      throw new TypeError("Failed to fetch");
    });

    await expect(probeServer()).resolves.toBe(false);
  });
});
