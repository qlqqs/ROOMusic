import { describe, expect, it, vi } from "vitest";
import { ApiError } from "../../shared/api";
import { createUploadQueue, type BatchStatus, type ChunkResult, type UploadApi, type UploadFileState, type UploadManifest } from "./upload-queue";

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
    await queue.retry("A/01.flac");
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
    expect(queue.snapshot().groups.map((group) => [group.name, group.cancelled])).toEqual([
      ["A", false],
      ["B", false],
      [null, true],
    ]);

    await queue.cancelAll();
    expect(api.cancelBatch).toHaveBeenCalledWith("b1");
    expect(queue.snapshot()).toMatchObject({ phase: "selecting", groups: [], batchId: null, rootId: "root-1" });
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
});
