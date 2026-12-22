// 上传队列：放在 React 之外，切换页面时上传不停；组件经 useSyncExternalStore 读取快照。
// 分块顺序发送，同时传两个文件；网络失败按退避重试，偏移不一致时从服务端记录的偏移续传。
import { isApiError } from "../../shared/api";
import { groupFiles, type PickedFile, type UploadGroup } from "./upload-files";

/** 单块上限：反向代理常把单次请求体限制在 100 MB 左右（Cloudflare Tunnel 等）。 */
export const UPLOAD_CHUNK_BYTES = 32 * 1024 * 1024;
const PARALLEL_FILES = 2;
const RETRY_DELAYS_MS = [1000, 2000, 4000] as const;
const POLL_MS = 1500;

/**
 * 文件状态（design.md §3）；queued 与 sending 只在浏览器里。same 是目标位置已有相同内容；
 * skipped 是目标位置已有同名但内容不同的文件，不覆盖。
 */
export type UploadFileState = "queued" | "sending" | "staged" | "same" | "skipped" | "published" | "failed" | "cancelled";

export type QueueFile = {
  path: string;
  file: File;
  audio: boolean;
  fileId: string | null;
  sent: number;
  state: UploadFileState;
};

/** cancelling 时取消请求还没返回，这一组先停发；服务端确认后才是 cancelled。 */
export type QueueGroupState = "active" | "cancelling" | "cancelled";

/** name 为 null 的是零散文件组。 */
export type QueueGroup = { name: string | null; folderId: string | null; state: QueueGroupState; files: QueueFile[] };

/** 上一批结束时被跳过的同名文件，留在页面上直到再选文件或关掉。 */
export type SkippedNotice = { rootId: string; paths: readonly string[] };

export type QueueSnapshot = {
  /**
   * selecting：在挑文件；starting：正在建批次，清单锁定；uploading：传输中；
   * finishing：都有结论，等服务端发布与开始扫描。
   */
  phase: "selecting" | "starting" | "uploading" | "finishing";
  /** 上传到哪个音乐目录；开始上传后不能再换。 */
  rootId: string | null;
  groups: readonly QueueGroup[];
  /** 选择时略过的不支持文件。 */
  skipped: readonly string[];
  /** 建批次失败（如空间不足）或等结论时批次被服务端拒绝：回到 selecting，组件显示原因。 */
  startError: unknown;
  notice: SkippedNotice | null;
};

export type UploadManifest = { rootId: string; folders: { name: string | null; files: { path: string; size: number }[] }[] };
export type CreatedBatch = { batchId: string; folders: { folderId: string; name: string | null; files: { fileId: string; path: string }[] }[] };
export type ChunkResult = { received: number; state: UploadFileState };
export type BatchStatus = {
  status: "uploading" | "finished" | "cancelled" | "interrupted";
  scanId: string | null;
  /** 各文件在服务端的状态：发布时才发现的同名文件或写入失败要同步回来。 */
  files: { fileId: string; state: UploadFileState; received: number }[];
};
export type FinishedBatch = { batchId: string; scanId: string | null; folders: number; looseFiles: number; tracks: number; skipped: number };

/** 队列用到的接口；默认实现在 api/uploads.ts，测试里换成替身。 */
export type UploadApi = {
  createBatch: (manifest: UploadManifest) => Promise<CreatedBatch>;
  putChunk: (batchId: string, fileId: string, offset: number, chunk: Blob, signal: AbortSignal, onProgress: (sent: number) => void) => Promise<ChunkResult>;
  /** 偏移与服务端不一致时，从错误里取出服务端已收到的字节数；不是这种错误时返回 null。 */
  currentOffset: (error: unknown) => number | null;
  cancelFolder: (batchId: string, folderId: string) => Promise<void>;
  cancelBatch: (batchId: string) => Promise<void>;
  batchStatus: (batchId: string) => Promise<BatchStatus>;
};

// 有结论的状态。浏览器这边重试用尽的 failed 不算：服务端那个文件还没收全，所在文件夹不会发布，等重试或取消文件夹。
const settled = new Set<UploadFileState>(["staged", "same", "skipped", "published", "cancelled"]);

export function isSettled(state: UploadFileState): boolean {
  return settled.has(state);
}

const initial: QueueSnapshot = { phase: "selecting", rootId: null, groups: [], skipped: [], startError: null, notice: null };

const sleep = (ms: number, signal: AbortSignal) =>
  new Promise<void>((resolve) => {
    const timer = setTimeout(resolve, ms);
    signal.addEventListener("abort", () => (clearTimeout(timer), resolve()), { once: true });
  });

/**
 * 一次上传。sending 是正在发送的文件与各自的中止控制。整次结束（传完、取消、会话结束）时中止 controller，
 * 之后才返回的请求一律丢弃。
 */
type Run = { batchId: string; controller: AbortController; sending: Map<string, AbortController> };

type QueueOptions = {
  window?: Pick<Window, "addEventListener" | "removeEventListener"> | undefined;
  /** 测试用：块大小、重试间隔与查询间隔。 */
  chunkBytes?: number;
  retryDelaysMs?: readonly number[];
  pollMs?: number;
};

export function createUploadQueue(api: UploadApi, options: QueueOptions = {}) {
  const chunkBytes = options.chunkBytes ?? UPLOAD_CHUNK_BYTES;
  const retryDelays = options.retryDelaysMs ?? RETRY_DELAYS_MS;
  const pollMs = options.pollMs ?? POLL_MS;
  let snapshot = initial;
  const listeners = new Set<() => void>();
  const finishedListeners = new Set<(batch: FinishedBatch) => void>();
  let run: Run | null = null;
  // 会话代数：endSession 加一；不属于某次上传的请求（建批次、全部取消）据此丢弃晚到的结果。
  let generation = 0;
  const win = options.window ?? (typeof window === "undefined" ? undefined : window);

  const warnBeforeUnload = (event: BeforeUnloadEvent) => {
    event.preventDefault();
  };

  const set = (next: QueueSnapshot) => {
    const wasActive = snapshot.phase !== "selecting";
    const active = next.phase !== "selecting";
    snapshot = next;
    if (active && !wasActive) win?.addEventListener("beforeunload", warnBeforeUnload);
    if (!active && wasActive) win?.removeEventListener("beforeunload", warnBeforeUnload);
    listeners.forEach((listener) => listener());
  };

  const stop = () => {
    run?.controller.abort();
    run = null;
  };

  /** 回到选择阶段，保留所选目录。 */
  const reset = (notice: SkippedNotice | null = null) => set({ ...initial, rootId: snapshot.rootId, notice });

  const updateGroup = (name: string | null, change: (group: QueueGroup) => QueueGroup) =>
    set({ ...snapshot, groups: snapshot.groups.map((group) => (group.name === name ? change(group) : group)) });

  const updateFile = (path: string, patch: Partial<QueueFile>) => {
    set({
      ...snapshot,
      groups: snapshot.groups.map((group) => (group.files.some((file) => file.path === path) ? { ...group, files: group.files.map((file) => (file.path === path ? { ...file, ...patch } : file)) } : group)),
    });
  };

  const findFile = (path: string) => snapshot.groups.flatMap((group) => group.files).find((file) => file.path === path);

  async function sendFile(batchId: string, path: string, signal: AbortSignal): Promise<void> {
    let attempt = 0;
    for (;;) {
      const current = findFile(path);
      if (current === undefined || current.fileId === null || signal.aborted) return;
      const { file, fileId } = current;
      let offset = current.sent;
      try {
        // 空文件也要发一次（长度 0 的块），服务端才能给出结论。
        do {
          const end = Math.min(offset + chunkBytes, file.size);
          const base = offset;
          const result = await api.putChunk(batchId, fileId, base, file.slice(base, end), signal, (sent) => updateFile(path, { sent: base + sent, state: "sending" }));
          offset = result.received;
          updateFile(path, { sent: offset, state: result.state === "staged" && offset < file.size ? "sending" : result.state });
          attempt = 0;
        } while (offset < file.size);
        return;
      } catch (error) {
        if (signal.aborted) return;
        const serverOffset = api.currentOffset(error);
        if (serverOffset !== null) {
          updateFile(path, { sent: serverOffset });
          continue;
        }
        if (attempt >= retryDelays.length || (isApiError(error) && error.failure.kind === "http" && error.failure.status < 500)) {
          updateFile(path, { state: "failed" });
          return;
        }
        await sleep(retryDelays[attempt] as number, signal);
        attempt += 1;
      }
    }
  }

  /** 一条发送线：逐个取待发的文件，取不到就停。正在取消的组先跳过。 */
  async function sendQueued(current: Run): Promise<void> {
    const { signal } = current.controller;
    while (!signal.aborted) {
      const next = snapshot.groups.filter((group) => group.state === "active").flatMap((group) => group.files).find((file) => file.state === "queued");
      if (next === undefined) return;
      const controller = new AbortController();
      signal.addEventListener("abort", () => controller.abort(), { once: true });
      current.sending.set(next.path, controller);
      updateFile(next.path, { state: "sending" });
      await sendFile(current.batchId, next.path, controller.signal);
      current.sending.delete(next.path);
      // 因取消这一组而中断：改回排队，取消不成时接着发。
      const interrupted = controller.signal.aborted && !signal.aborted;
      if (interrupted && findFile(next.path)?.state === "sending") updateFile(next.path, { state: "queued" });
    }
  }

  /** 把同时发送的文件补足到 PARALLEL_FILES 个，都停下后看能不能收尾。 */
  async function pump(current: Run): Promise<void> {
    await Promise.all(Array.from({ length: PARALLEL_FILES - current.sending.size }, () => sendQueued(current)));
    await maybeFinish(current);
  }

  /** 把服务端的文件状态并进未取消的组。 */
  const syncFiles = (status: BatchStatus) => {
    const server = new Map(status.files.map((file) => [file.fileId, file]));
    return snapshot.groups.map((group) =>
      group.state === "cancelled"
        ? group
        : {
            ...group,
            files: group.files.map((file) => {
              const latest = file.fileId === null ? undefined : server.get(file.fileId);
              return latest === undefined ? file : { ...file, state: latest.state, sent: latest.received };
            }),
          },
    );
  };

  /** 所有文件都有结论后，等服务端发布并开始扫描，再通知并清空队列。 */
  async function maybeFinish({ batchId, controller: { signal } }: Run): Promise<void> {
    if (signal.aborted || snapshot.phase !== "uploading") return;
    const files = snapshot.groups.flatMap((group) => group.files);
    if (!files.every((file) => isSettled(file.state))) return;
    set({ ...snapshot, phase: "finishing" });
    let status: BatchStatus;
    for (;;) {
      try {
        status = await api.batchStatus(batchId);
        if (signal.aborted) return;
        const groups = syncFiles(status);
        if (status.status !== "uploading") {
          set({ ...snapshot, groups });
          break;
        }
        // 发布时写入失败：回到上传中，让管理员重试或取消。
        if (groups.some((group) => group.state !== "cancelled" && group.files.some((file) => !isSettled(file.state)))) {
          set({ ...snapshot, phase: "uploading", groups });
          return;
        }
      } catch (error) {
        if (signal.aborted) return;
        // 服务端拒绝（批次已不存在、会话失效等）就不再问，回到选择阶段显示原因；
        // 其余失败稍后再问：批次在服务端有结论，不会因为这里重试而重复发布。
        if (isApiError(error) && error.failure.kind === "http" && error.failure.status < 500) {
          stop();
          set({ ...initial, rootId: snapshot.rootId, startError: error });
          return;
        }
      }
      await sleep(pollMs, signal);
      if (signal.aborted) return;
    }
    const kept = snapshot.groups.filter((group) => group.state !== "cancelled");
    const keptFiles = kept.flatMap((group) => group.files);
    const skippedPaths = keptFiles.filter((file) => file.state === "skipped").map((file) => file.path);
    const finished: FinishedBatch = {
      batchId,
      scanId: status.scanId,
      folders: kept.filter((group) => group.name !== null).length,
      looseFiles: kept.find((group) => group.name === null)?.files.length ?? 0,
      tracks: keptFiles.filter((file) => file.audio && (file.state === "staged" || file.state === "published")).length,
      skipped: skippedPaths.length,
    };
    stop();
    reset(skippedPaths.length === 0 || snapshot.rootId === null ? null : { rootId: snapshot.rootId, paths: skippedPaths });
    finishedListeners.forEach((listener) => listener(finished));
  }

  return {
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => void listeners.delete(listener);
    },
    snapshot: () => snapshot,
    onFinished(listener: (batch: FinishedBatch) => void) {
      finishedListeners.add(listener);
      return () => void finishedListeners.delete(listener);
    },

    /** 选择阶段换目标目录。 */
    setRoot(rootId: string) {
      if (snapshot.phase !== "selecting" || snapshot.rootId === rootId) return;
      set({ ...snapshot, rootId, startError: null });
    },
    /** 选择阶段加入文件；上传开始后不能再加。 */
    add(picked: readonly PickedFile[]) {
      if (snapshot.phase !== "selecting") return;
      const plain: UploadGroup[] = snapshot.groups.map((group) => ({ name: group.name, files: group.files.map(({ path, file, audio }) => ({ path, file, audio })) }));
      const { groups, skipped } = groupFiles(plain, picked);
      set({
        ...snapshot,
        startError: null,
        notice: null,
        skipped: [...snapshot.skipped, ...skipped],
        groups: groups.map((group) => ({ ...group, folderId: null, state: "active", files: group.files.map((entry) => ({ ...entry, fileId: null, sent: 0, state: "queued" as const })) })),
      });
    },
    removeGroup(name: string | null) {
      if (snapshot.phase !== "selecting") return;
      set({ ...snapshot, groups: snapshot.groups.filter((group) => group.name !== name) });
    },
    clear() {
      if (snapshot.phase !== "selecting") return;
      reset();
    },
    dismissNotice() {
      if (snapshot.notice !== null) set({ ...snapshot, notice: null });
    },

    async start() {
      const { rootId } = snapshot;
      if (snapshot.phase !== "selecting" || snapshot.groups.length === 0 || rootId === null) return;
      const manifest: UploadManifest = { rootId, folders: snapshot.groups.map((group) => ({ name: group.name, files: group.files.map((file) => ({ path: file.path, size: file.file.size })) })) };
      // 同步进入 starting：建批次返回前，重复开始、清空、移除与拖入都被挡住。
      set({ ...snapshot, phase: "starting", startError: null, notice: null });
      const session = generation;
      let created: CreatedBatch;
      try {
        created = await api.createBatch(manifest);
      } catch (error) {
        if (session === generation) set({ ...snapshot, phase: "selecting", startError: error });
        return;
      }
      // 建批次期间会话结束：队列已重置，这一批交给服务端的过期清理。
      if (session !== generation) return;
      const ids = new Map(created.folders.flatMap((folder) => folder.files.map((file) => [file.path, file.fileId] as const)));
      const folderIds = new Map(created.folders.map((folder) => [folder.name, folder.folderId]));
      set({
        ...snapshot,
        phase: "uploading",
        groups: snapshot.groups.map((group) => ({ ...group, folderId: folderIds.get(group.name) ?? null, files: group.files.map((file) => ({ ...file, fileId: ids.get(file.path) ?? null })) })),
      });
      run = { batchId: created.batchId, controller: new AbortController(), sending: new Map() };
      await pump(run);
    },

    /** 一组里失败的文件都改回排队，从服务端已收到的位置续传。 */
    async retryGroup(name: string | null) {
      if (run === null) return;
      updateGroup(name, (group) => ({ ...group, files: group.files.map((file) => (file.state === "failed" ? { ...file, state: "queued" } : file)) }));
      await pump(run);
    },

    /** 取消一组：先停发，服务端确认后才算取消；请求失败时接着上传，错误交给界面。 */
    async cancelGroup(name: string | null) {
      const current = run;
      const group = snapshot.groups.find((item) => item.name === name);
      if (current === null || group === undefined || group.folderId === null || group.state !== "active") return;
      const { signal } = current.controller;
      updateGroup(name, (item) => ({ ...item, state: "cancelling" }));
      group.files.forEach((file) => current.sending.get(file.path)?.abort());
      try {
        await api.cancelFolder(current.batchId, group.folderId);
      } catch (error) {
        if (signal.aborted) return;
        updateGroup(name, (item) => ({ ...item, state: "active" }));
        void pump(current);
        throw error;
      }
      if (signal.aborted) return;
      updateGroup(name, (item) => ({ ...item, state: "cancelled", files: item.files.map((file) => (isSettled(file.state) ? file : { ...file, state: "cancelled" })) }));
      if (snapshot.groups.every((item) => item.state === "cancelled")) {
        stop();
        reset();
        return;
      }
      await maybeFinish(current);
    },

    /** 全部取消：立刻停下并清空清单；请求失败时，未完成的批次交给服务端的过期清理。 */
    async cancelAll() {
      if (run === null) return;
      const { batchId } = run;
      const session = generation;
      stop();
      reset();
      try {
        await api.cancelBatch(batchId);
      } catch (error) {
        if (session === generation) throw error;
      }
    },

    /**
     * 会话结束：停下所有发送并清空队列（包括所选目录），下一位用户看不到上一位的清单。
     * 这时请求已经不被接受，未完成的批次交给服务端的过期清理。
     */
    endSession() {
      generation += 1;
      stop();
      set(initial);
    },
  };
}

export type UploadQueue = ReturnType<typeof createUploadQueue>;
