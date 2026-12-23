import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../../shared/api";
import { deferred } from "../../test/deferred";
import { createUploadQueue, type BatchStatus, type ChunkResult, type UploadApi, type UploadFileState, type UploadManifest, type UploadQueue } from "./upload-queue";

const pick = (relativePath: string, size: number) => ({ file: new File([new Uint8Array(size)], relativePath.split("/").pop() ?? relativePath), relativePath });

type Received = Map<string, number>;

/** 替身后端：记录每个文件收到的字节数，传满时给出 conclusions 里的结论（默认 staged）。 */
function fakeApi(options: { conclusions?: Record<string, UploadFileState>; status?: () => BatchStatus } = {}) {
  const received: Received = new Map();
  const sizes = new Map<string, number>();
  const paths = new Map<string, string>();
  const calls: string[] = [];
  const api: UploadApi = {
    createBatch: vi.fn(async (manifest: UploadManifest) => ({
      batchId: "b1",
      folders: manifest.folders.map((folder, i) => ({
        folderId: `f${i}`,
        name: folder.name,
        files: folder.files.map((file) => {
          const fileId = `id:${file.path}`;
          sizes.set(fileId, file.size);
          paths.set(fileId, file.path);
          received.set(fileId, 0);
          return { fileId, path: file.path };
        }),
      })),
    })),
    putChunk: vi.fn(async (_batch, fileId, offset, chunk, _signal, onProgress): Promise<ChunkResult> => {
      calls.push(`${fileId}@${offset}+${chunk.size}`);
      const current = received.get(fileId) ?? 0;
      if (offset !== current) throw new ApiError({ kind: "http", status: 409, code: "offset_mismatch", message: "", requestId: "r" }, { body: { received: current } });
      onProgress(chunk.size);
      const total = current + chunk.size;
      received.set(fileId, total);
      const size = sizes.get(fileId) ?? 0;
      return { received: total, state: total < size ? "staged" : (options.conclusions?.[paths.get(fileId) ?? ""] ?? "staged") };
    }),
    currentOffset: (error) => {
      if (error instanceof ApiError && error.failure.kind === "http" && error.failure.status === 409) return (error.body as { received: number }).received;
      return null;
    },
    cancelFolder: vi.fn(async () => {}),
    cancelBatch: vi.fn(async () => {}),
    batchStatus: vi.fn(async () => options.status?.() ?? { status: "finished" as const, scanId: "scan-1", files: [] }),
  };
  return { api, received, calls };
}

/** 第一块停在发送中，直到这个文件被中断；返回的 Promise 在它开始发送时完成。 */
function holdFirstChunk(api: UploadApi): Promise<AbortSignal> {
  const started = deferred<AbortSignal>();
  vi.mocked(api.putChunk).mockImplementationOnce(async (_batch, _file, _offset, _chunk, signal) => {
    started.resolve(signal);
    return new Promise((_resolve, reject) => signal.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")), { once: true }));
  });
  return started.promise;
}

/** 换上会让出一轮的发送，并记录同时在发送的文件数。 */
function countSending(api: UploadApi, put: UploadApi["putChunk"]) {
  const load = { active: 0, most: 0 };
  vi.mocked(api.putChunk).mockImplementation(async (...args) => {
    load.active += 1;
    load.most = Math.max(load.most, load.active);
    try {
      await new Promise((resolve) => setTimeout(resolve));
      return await put(...args);
    } finally {
      load.active -= 1;
    }
  });
  return load;
}

const networkError = () => new ApiError({ kind: "network", requestId: "r" });

describe("upload queue", () => {
  it("带目标目录分块上传文件夹与零散文件，全部有结论后等服务端结束并通知、清空清单", async () => {
    const { api, calls } = fakeApi();
    const win = { addEventListener: vi.fn(), removeEventListener: vi.fn() };
    const queue = createUploadQueue(api, { window: win, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("Album/01.flac", 10), pick("Album/cover.jpg", 3), pick("x.mp3", 0)]);
    expect(queue.snapshot().groups.map((group) => group.name)).toEqual(["Album", null]);

    await queue.start();

    expect(api.createBatch).toHaveBeenCalledWith({
      rootId: "root-1",
      folders: [
        { name: "Album", files: [{ path: "Album/01.flac", size: 10 }, { path: "Album/cover.jpg", size: 3 }] },
        { name: null, files: [{ path: "x.mp3", size: 0 }] },
      ],
    });
    expect(calls.filter((call) => call.startsWith("id:Album/01.flac"))).toEqual(["id:Album/01.flac@0+4", "id:Album/01.flac@4+4", "id:Album/01.flac@8+2"]);
    // 空文件也发一次。
    expect(calls).toContain("id:x.mp3@0+0");
    expect(finished).toHaveBeenCalledWith({ batchId: "b1", scanId: "scan-1", folders: 1, looseFiles: 1, tracks: 2, skipped: 0 });
    // 回到选择阶段，目标目录保留。
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: "root-1", notice: null });
    expect(win.addEventListener).toHaveBeenCalledWith("beforeunload", expect.any(Function));
    expect(win.removeEventListener).toHaveBeenCalledWith("beforeunload", expect.any(Function));
  });

  it("没有目标目录时不开始；上传开始后不能换目录", async () => {
    const { api } = fakeApi({ status: () => ({ status: "uploading", scanId: null, files: [{ fileId: "id:A/01.flac", state: "failed", received: 0 }] }) });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    queue.add([pick("A/01.flac", 2)]);
    await queue.start();
    expect(api.createBatch).not.toHaveBeenCalled();

    queue.setRoot("root-1");
    await queue.start();
    queue.setRoot("root-2");
    expect(queue.snapshot().rootId).toBe("root-1");
  });

  it("偏移与服务端不一致时从服务端的偏移续传", async () => {
    const { api, received, calls } = fakeApi();
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 8)]);
    // 服务端已经收到前 4 字节（上一次请求的响应丢了）。
    vi.mocked(api.createBatch).mockImplementationOnce(async () => {
      received.set("id:A/01.flac", 4);
      return { batchId: "b1", folders: [{ folderId: "f0", name: "A", files: [{ fileId: "id:A/01.flac", path: "A/01.flac" }] }] };
    });
    await queue.start();
    expect(calls).toEqual(["id:A/01.flac@0+4", "id:A/01.flac@4+4"]);
  });

  it("网络失败重试用尽后标为失败，不结束批次；重试后续传并结束", async () => {
    const { api, calls } = fakeApi();
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [0] });
    const finished = vi.fn();
    queue.onFinished(finished);
    const put = vi.mocked(api.putChunk).getMockImplementation() as UploadApi["putChunk"];
    vi.mocked(api.putChunk)
      .mockImplementationOnce(put)
      .mockRejectedValueOnce(new ApiError({ kind: "network", requestId: "r" }))
      .mockRejectedValueOnce(new ApiError({ kind: "network", requestId: "r" }));
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 8)]);
    await queue.start();
    expect(queue.snapshot().groups[0]?.files[0]).toMatchObject({ state: "failed", sent: 4 });
    expect(finished).not.toHaveBeenCalled();

    vi.mocked(api.putChunk).mockImplementation(put);
    await queue.retryGroup("A");
    expect(calls).toEqual(["id:A/01.flac@0+4", "id:A/01.flac@4+4"]);
    expect(finished).toHaveBeenCalledTimes(1);
  });

  it("已有同名文件：内容相同与不同都算有结论，不同的记进结束后的提示", async () => {
    const { api } = fakeApi({ conclusions: { "A/01.flac": "skipped", "A/02.flac": "same" } });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2), pick("A/02.flac", 2), pick("A/03.flac", 2)]);
    await queue.start();
    expect(finished).toHaveBeenCalledWith({ batchId: "b1", scanId: "scan-1", folders: 1, looseFiles: 0, tracks: 1, skipped: 1 });
    expect(queue.snapshot().notice).toEqual({ rootId: "root-1", paths: ["A/01.flac"] });

    // 再选文件时提示消失。
    queue.add([pick("B/01.flac", 1)]);
    expect(queue.snapshot().notice).toBeNull();
  });

  it("发布时目标被另一批占用：以服务端的结论为准", async () => {
    const { api } = fakeApi({ status: () => ({ status: "finished", scanId: "scan-2", files: [{ fileId: "id:A/01.flac", state: "skipped", received: 2 }] }) });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    await queue.start();
    expect(finished).toHaveBeenCalledWith(expect.objectContaining({ tracks: 0, skipped: 1 }));
    expect(queue.snapshot().notice?.paths).toEqual(["A/01.flac"]);
  });

  it("服务端还在发布时继续查询，直到批次结束", async () => {
    const statuses: BatchStatus[] = [
      { status: "uploading", scanId: null, files: [{ fileId: "id:A/01.flac", state: "staged", received: 2 }] },
      { status: "finished", scanId: "scan-9", files: [] },
    ];
    const { api } = fakeApi({ status: () => statuses.shift() ?? { status: "finished", scanId: "scan-9", files: [] } });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    await queue.start();
    expect(api.batchStatus).toHaveBeenCalledTimes(2);
    expect(finished).toHaveBeenCalledWith(expect.objectContaining({ scanId: "scan-9" }));
  });

  it("发布时写入失败：同步服务端状态，回到上传中等管理员重试", async () => {
    const { api } = fakeApi({ status: () => ({ status: "uploading", scanId: null, files: [{ fileId: "id:A/01.flac", state: "failed", received: 2 }] }) });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    await queue.start();
    expect(queue.snapshot().phase).toBe("uploading");
    expect(queue.snapshot().groups[0]?.files[0]?.state).toBe("failed");
    expect(finished).not.toHaveBeenCalled();
  });

  it("取消一组时通知服务端，其余继续；全部取消后清单清空", async () => {
    const { api } = fakeApi();
    const put = vi.mocked(api.putChunk).getMockImplementation() as UploadApi["putChunk"];
    // A 第一块之后一直失败（不重试），留在上传中。
    vi.mocked(api.putChunk).mockImplementation(async (batch, fileId, ...rest) => {
      if (fileId.startsWith("id:B/")) return put(batch, fileId, ...rest);
      throw new ApiError({ kind: "network", requestId: "r" });
    });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2), pick("B/01.flac", 2), pick("c.flac", 2)]);
    await queue.start();

    await queue.cancelGroup(null);
    expect(api.cancelFolder).toHaveBeenCalledWith("b1", "f2");
    expect(queue.snapshot().groups.map((group) => [group.name, group.state])).toEqual([
      ["A", "active"],
      ["B", "active"],
      [null, "cancelled"],
    ]);

    await queue.cancelAll();
    expect(api.cancelBatch).toHaveBeenCalledWith("b1");
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: "root-1" });
  });

  it("取消一组：服务端确认前不算已取消，也不发送这一组；确认后其余照常结束", async () => {
    const { api, calls } = fakeApi();
    const sending = holdFirstChunk(api);
    const confirmed = deferred<void>();
    vi.mocked(api.cancelFolder).mockImplementationOnce(() => confirmed.promise);
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 8), pick("A/02.flac", 8), pick("B/01.flac", 2)]);
    const started = queue.start();
    await sending;
    const cancelled = queue.cancelGroup("A");
    await started;
    expect(queue.snapshot().groups.map((group) => [group.name, group.state])).toEqual([
      ["A", "cancelling"],
      ["B", "active"],
    ]);
    expect(finished).not.toHaveBeenCalled();
    const sent = calls.length;

    confirmed.resolve();
    await cancelled;
    expect(calls).toHaveLength(sent);
    expect(finished).toHaveBeenCalledWith(expect.objectContaining({ folders: 1, tracks: 1 }));
  });

  it("取消请求失败：这一组接着上传到结束，错误交给界面", async () => {
    const { api, calls } = fakeApi();
    const sending = holdFirstChunk(api);
    const error = networkError();
    vi.mocked(api.cancelFolder).mockRejectedValueOnce(error);
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 8)]);
    void queue.start();
    await sending;
    await expect(queue.cancelGroup("A")).rejects.toBe(error);
    await vi.waitFor(() => expect(finished).toHaveBeenCalledWith(expect.objectContaining({ folders: 1, tracks: 1 })));
    expect(calls).toEqual(["id:A/01.flac@0+4", "id:A/01.flac@4+4"]);
  });

  it("重试一组：失败的文件全部重传，同时发送的不超过两个", async () => {
    const { api } = fakeApi();
    const put = vi.mocked(api.putChunk).getMockImplementation() as UploadApi["putChunk"];
    vi.mocked(api.putChunk).mockRejectedValue(networkError());
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add(Array.from({ length: 20 }, (_, i) => pick(`A/${i}.flac`, 2)));
    await queue.start();
    expect(queue.snapshot().groups[0]?.files.every((file) => file.state === "failed")).toBe(true);

    const load = countSending(api, put);
    await queue.retryGroup("A");
    expect(finished).toHaveBeenCalledWith(expect.objectContaining({ tracks: 20 }));
    expect(load.most).toBe(2);
  });

  it("另一组还在发送时重试：等空出来再传，同时发送的仍不超过两个", async () => {
    const { api, received } = fakeApi();
    const put = vi.mocked(api.putChunk).getMockImplementation() as UploadApi["putChunk"];
    const release = deferred<void>();
    const load = countSending(api, async (batch, fileId, ...rest) => {
      if (fileId.startsWith("id:B/")) await release.promise;
      else if (!retried) throw networkError();
      return put(batch, fileId, ...rest);
    });
    let retried = false;
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2), pick("B/01.flac", 2), pick("B/02.flac", 2)]);
    const started = queue.start();
    await vi.waitFor(() => expect(load.active).toBe(2));
    expect(queue.snapshot().groups[0]?.files[0]?.state).toBe("failed");

    retried = true;
    await queue.retryGroup("A");
    expect(received.get("id:A/01.flac")).toBe(0);
    release.resolve();
    await started;
    expect(finished).toHaveBeenCalledWith(expect.objectContaining({ tracks: 3 }));
    expect(load.most).toBe(2);
  });

  it("建批次失败时留在选择阶段并保留原因", async () => {
    const { api } = fakeApi();
    const error = new ApiError({ kind: "http", status: 507, code: "insufficient_space", message: "", requestId: "r" });
    vi.mocked(api.createBatch).mockRejectedValueOnce(error);
    const queue = createUploadQueue(api, { window: undefined });
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    await queue.start();
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", startError: error });
    expect(queue.snapshot().groups).toHaveLength(1);
  });

  it("开始后同步进入 starting：建批次返回前重复开始不建第二批，清空、移除与加入文件都无效", async () => {
    const { api, calls } = fakeApi();
    const create = vi.mocked(api.createBatch).getMockImplementation() as UploadApi["createBatch"];
    const pending = deferred<void>();
    vi.mocked(api.createBatch).mockImplementationOnce(async (manifest) => {
      await pending.promise;
      return create(manifest);
    });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2), pick("b.flac", 2)]);
    const started = queue.start();
    expect(queue.snapshot().phase).toBe("starting");

    const again = queue.start();
    queue.clear();
    queue.removeGroup("A");
    queue.add([pick("C/01.flac", 2)]);
    queue.setRoot("root-2");
    expect(queue.snapshot()).toMatchObject({ phase: "starting", rootId: "root-1" });
    expect(queue.snapshot().groups.map((group) => group.name)).toEqual(["A", null]);
    await again;
    expect(api.createBatch).toHaveBeenCalledTimes(1);

    pending.resolve();
    await started;
    expect(api.createBatch).toHaveBeenCalledTimes(1);
    expect(calls.sort()).toEqual(["id:A/01.flac@0+2", "id:b.flac@0+2"]);
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: "root-1" });
  });

  it("等结论时服务端回 4xx：停止轮询，回到选择阶段并显示原因", async () => {
    const error = new ApiError({ kind: "http", status: 404, code: "not_found", message: "", requestId: "r" });
    let polls = 0;
    const { api } = fakeApi({ status: () => {
      polls += 1;
      // 只为让改动前的实现（吞掉 4xx 一直问）能结束：第三次起给出结论。
      if (polls >= 3) return { status: "finished", scanId: "scan-1", files: [] };
      throw error;
    } });
    const win = { addEventListener: vi.fn(), removeEventListener: vi.fn() };
    const queue = createUploadQueue(api, { window: win, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    await queue.start();
    expect(api.batchStatus).toHaveBeenCalledTimes(1);
    expect(finished).not.toHaveBeenCalled();
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: "root-1", startError: error });
    expect(win.removeEventListener).toHaveBeenCalledWith("beforeunload", expect.any(Function));
  });

  it("等结论时服务端回 5xx 或网络失败：继续轮询直到有结论", async () => {
    const failures = [
      new ApiError({ kind: "http", status: 503, code: "unavailable", message: "", requestId: "r" }),
      new ApiError({ kind: "network", requestId: "r" }),
    ];
    const { api } = fakeApi({ status: () => {
      const failure = failures.shift();
      if (failure !== undefined) throw failure;
      return { status: "finished", scanId: "scan-1", files: [] };
    } });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    await queue.start();
    expect(api.batchStatus).toHaveBeenCalledTimes(3);
    expect(finished).toHaveBeenCalledWith(expect.objectContaining({ scanId: "scan-1" }));
    expect(queue.snapshot().startError).toBeNull();
  });

  it("会话在建批次期间结束：晚到的结果被丢弃，不发送文件，队列与所选目录都清空", async () => {
    const { api, calls } = fakeApi();
    const create = vi.mocked(api.createBatch).getMockImplementation() as UploadApi["createBatch"];
    const pending = deferred<void>();
    vi.mocked(api.createBatch).mockImplementationOnce(async (manifest) => {
      await pending.promise;
      return create(manifest);
    });
    const win = { addEventListener: vi.fn(), removeEventListener: vi.fn() };
    const queue = createUploadQueue(api, { window: win, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    const started = queue.start();
    queue.endSession();
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: null, startError: null });
    expect(win.removeEventListener).toHaveBeenCalledWith("beforeunload", expect.any(Function));

    pending.resolve();
    await started;
    expect(calls).toEqual([]);
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: null });
  });

  it("会话在建批次失败前结束：失败原因不带进下一个会话", async () => {
    const { api } = fakeApi();
    const pending = deferred<void>();
    vi.mocked(api.createBatch).mockImplementationOnce(async () => {
      await pending.promise;
      throw new ApiError({ kind: "http", status: 507, code: "insufficient_space", message: "", requestId: "r" });
    });
    const queue = createUploadQueue(api, { window: undefined });
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    const started = queue.start();
    queue.endSession();
    pending.resolve();
    await started;
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: null, startError: null });
  });

  it("会话在上传中结束：中止正在发送的块，之后不再发送，队列清空", async () => {
    const { api, calls } = fakeApi();
    const sending = holdFirstChunk(api);
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 8)]);
    const started = queue.start();
    const signal = await sending;
    queue.endSession();
    expect(signal.aborted).toBe(true);
    await started;
    expect(calls).toEqual([]);
    expect(api.batchStatus).not.toHaveBeenCalled();
    expect(finished).not.toHaveBeenCalled();
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: null });
  });

  it.each<[string, () => BatchStatus]>([
    ["批次结论", () => ({ status: "finished", scanId: "scan-1", files: [{ fileId: "id:A/01.flac", state: "skipped", received: 2 }] })],
    [
      "登录失效的错误",
      () => {
        throw new ApiError({ kind: "http", status: 401, code: "unauthorized", message: "", requestId: "r" });
      },
    ],
  ])("会话结束后才返回的%s：丢弃，不改下一位用户的清单", async (_name, reply) => {
    const { api } = fakeApi();
    const asked = deferred<void>();
    const answer = deferred<void>();
    vi.mocked(api.batchStatus).mockImplementationOnce(async () => {
      asked.resolve();
      await answer.promise;
      return reply();
    });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    const finished = vi.fn();
    queue.onFinished(finished);
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 2)]);
    const started = queue.start();
    await asked.promise;

    queue.endSession();
    queue.setRoot("root-2");
    queue.add([pick("B/01.flac", 2)]);
    const next = queue.snapshot();
    answer.resolve();
    await started;
    expect(queue.snapshot()).toBe(next);
    expect(finished).not.toHaveBeenCalled();
  });

  it.each<["cancelFolder" | "cancelBatch", (queue: UploadQueue) => Promise<void>]>([
    ["cancelFolder", (queue) => queue.cancelGroup("A")],
    ["cancelBatch", (queue) => queue.cancelAll()],
  ])("会话结束后才失败的 %s：不再报给界面", async (request, cancel) => {
    const { api } = fakeApi();
    const sending = holdFirstChunk(api);
    const answer = deferred<void>();
    vi.mocked(api[request]).mockImplementationOnce(async () => {
      await answer.promise;
      throw networkError();
    });
    const queue = createUploadQueue(api, { window: undefined, chunkBytes: 4, pollMs: 0, retryDelaysMs: [] });
    queue.setRoot("root-1");
    queue.add([pick("A/01.flac", 8)]);
    void queue.start();
    await sending;
    const cancelled = cancel(queue);
    queue.endSession();
    answer.resolve();
    await expect(cancelled).resolves.toBeUndefined();
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: null });
  });
});
