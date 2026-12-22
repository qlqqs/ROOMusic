import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { endUploadSession, uploadQueue } from "../features/library/upload-store";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession, type FakeApi } from "../test/fake-api";
import { installLibraryApi } from "../test/fake-library";
import { jsonResponse } from "../test/http";
import { renderApp } from "../test/render-app";

const base = "/api/v1/library/uploads";
const writable = { root_id: "00000000-0000-4000-8000-0000000000a1", name: "合成曲库", path: "/music/合成曲库", writable: true, available_bytes: 10_000_000_000 };
const readOnly = { root_id: "00000000-0000-4000-8000-0000000000a2", name: "只读曲库", path: "/music/只读曲库", writable: false, available_bytes: 0 };
const time = "2026-12-02T08:00:00Z";
const uuid = (n: number) => `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const batchId = uuid(900);
const scanId = uuid(901);

type Manifest = { root_id: string; folders: { name: string | null; files: { relative_path: string; size: number }[] }[] };
type ServerFile = { id: string; relative_path: string; size: number; received: number; state: string; error: null };

/** 后端替身：建批次时按清单分配 ID，分块经 XMLHttpRequest 到达，fileStates 决定传满后的结论；holdFirstPut 时第一块停住，直到被中断。 */
function uploadBackend(api: FakeApi, options: { targets?: unknown[]; fileStates?: Record<string, string>; failFirstPut?: boolean; holdFirstPut?: boolean; recent?: unknown[]; holdCreate?: Promise<void> } = {}) {
  const files = new Map<string, ServerFile>();
  let manifest: Manifest | null = null;
  let finished = false;
  api.on("GET", `${base}/targets`, () => jsonResponse(200, { items: options.targets ?? [writable, readOnly] }));
  api.on("GET", base, () => jsonResponse(200, { items: options.recent ?? [], pagination: { page: 1, page_size: 10, total: (options.recent ?? []).length } }));

  const batch = () => ({
    id: batchId,
    status: finished ? "finished" : "uploading",
    root_id: manifest?.root_id ?? null,
    root_name: "合成曲库",
    created_at: time,
    updated_at: time,
    finished_at: finished ? time : null,
    scan_id: finished ? scanId : null,
    scan_status: finished ? "running" : null,
    token_name: null,
    folders: (manifest?.folders ?? []).map((folder, i) => ({
      id: uuid(100 + i),
      name: folder.name,
      status: "done",
      track_count: folder.files.length,
      total_bytes: folder.files.reduce((sum, file) => sum + file.size, 0),
      files: folder.files.map((file) => files.get(file.relative_path)),
    })),
  });
  api.on("POST", base, async (request) => {
    await options.holdCreate;
    manifest = request.body as Manifest;
    let n = 200;
    for (const folder of manifest.folders) for (const file of folder.files) files.set(file.relative_path, { id: uuid(n++), relative_path: file.relative_path, size: file.size, received: 0, state: "pending", error: null });
    return jsonResponse(201, batch());
  });
  api.on("GET", new RegExp(`^${base}/${batchId}$`), () => {
    finished = [...files.values()].every((file) => file.state !== "pending");
    return jsonResponse(200, batch());
  });

  const puts: string[] = [];
  let failNext = options.failFirstPut ?? false;
  let holdNext = options.holdFirstPut ?? false;
  class ChunkRequest extends EventTarget {
    upload = new EventTarget();
    path = "";
    status = 200;
    responseText = "";
    open(_method: string, path: string) {
      this.path = path;
    }
    setRequestHeader() {}
    getResponseHeader() {
      return "application/json";
    }
    abort() {
      this.dispatchEvent(new Event("abort"));
    }
    send(chunk: Blob) {
      const id = /files\/([^?]+)/.exec(this.path)?.[1];
      const file = [...files.values()].find((item) => item.id === id);
      if (file === undefined) throw new Error(`没有这个文件：${this.path}`);
      puts.push(file.relative_path);
      if (holdNext) {
        holdNext = false;
        return;
      }
      if (failNext) {
        failNext = false;
        this.status = 400;
        this.responseText = JSON.stringify({ error: { code: "invalid_input", message: "分块无效" }, request_id: "r" });
      } else {
        file.received += chunk.size;
        if (file.received === file.size) file.state = options.fileStates?.[file.relative_path] ?? "staged";
        this.responseText = JSON.stringify(file);
      }
      queueMicrotask(() => this.dispatchEvent(new Event("load")));
    }
  }
  vi.stubGlobal("XMLHttpRequest", ChunkRequest);
  return { puts, manifest: () => manifest };
}

function setup(options: Parameters<typeof uploadBackend>[1] = {}) {
  const api = installFakeApi();
  installFakeSession(api, { current: "curator" });
  installLibraryApi(api);
  const backend = uploadBackend(api, options);
  const user = userEvent.setup();
  const { runtime } = renderApp({ path: "/settings/library?tab=upload" });
  return { api, backend, user, runtime };
}

const inFolder = (path: string, size = 4) => {
  const file = new File([new Uint8Array(size)], path.split("/").pop() ?? path);
  Object.defineProperty(file, "webkitRelativePath", { value: path });
  return file;
};

async function chooseFolder(user: ReturnType<typeof userEvent.setup>, files: File[]) {
  await screen.findByRole("button", { name: "选择文件夹" });
  const input = document.querySelector<HTMLInputElement>("input[webkitdirectory]");
  if (input === null) throw new Error("找不到选择文件夹的输入框");
  await user.upload(input, files);
}

async function chooseFiles(user: ReturnType<typeof userEvent.setup>, files: File[]) {
  const input = document.querySelector<HTMLInputElement>('input[type="file"]:not([webkitdirectory])');
  if (input === null) throw new Error("找不到选择文件的输入框");
  await user.upload(input, files);
}

afterEach(() => {
  endUploadSession();
  window.localStorage.clear();
});

describe("曲库的上传标签页", () => {
  it("没有启用中的目录时提示先添加，链接到目录与扫描", async () => {
    setup({ targets: [] });
    const notice = await screen.findByText("还没有可上传的音乐目录");
    expect(within(notice.closest("[role=status]") as HTMLElement).getByRole("link", { name: "前往“目录与扫描”添加" }).getAttribute("href")).toBe("/settings/library");
    expect(screen.queryByRole("button", { name: "选择文件夹" })).toBeNull();
  });

  it("目录都只读时说明怎么开写入权限，不显示拖放区", async () => {
    setup({ targets: [readOnly] });
    expect(await screen.findByText("所有音乐目录均为只读")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "选择文件夹" })).toBeNull();
  });

  it("默认选可写的目录，只读的不可选；文件夹与零散文件分组上传到所选目录，结束后提示并链接到扫描", async () => {
    const addListener = vi.spyOn(window, "addEventListener");
    const { api, backend, user } = setup();
    const picker = (await screen.findByRole("combobox", { name: "上传到" })) as HTMLSelectElement;
    await waitFor(() => expect(picker.value).toBe(writable.root_id));
    expect((within(picker).getByRole("option", { name: "只读曲库（只读）" }) as HTMLOptionElement).disabled).toBe(true);
    expect(screen.getByText(/\/music\/合成曲库 · 剩余/)).toBeTruthy();

    await chooseFolder(user, [inFolder("Kind of Blue/CD1/01.flac", 6), inFolder("Kind of Blue/cover.jpg", 2), inFolder("Kind of Blue/desktop.ini", 1)]);
    await chooseFiles(user, [new File([new Uint8Array(3)], "a.mp3"), new File([new Uint8Array(3)], "b.flac")]);
    const list = within(screen.getByRole("list", { name: "上传清单" }));
    expect(list.getByText("Kind of Blue")).toBeTruthy();
    expect(list.getByText("零散文件")).toBeTruthy();
    expect(screen.getByText("已跳过 1 个不支持的文件")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: /^上传 3 首/ }));

    expect(backend.manifest()).toEqual({
      root_id: writable.root_id,
      folders: [
        { name: "Kind of Blue", files: [{ relative_path: "Kind of Blue/CD1/01.flac", size: 6 }, { relative_path: "Kind of Blue/cover.jpg", size: 2 }] },
        { name: null, files: [{ relative_path: "a.mp3", size: 3 }, { relative_path: "b.flac", size: 3 }] },
      ],
    });
    expect(addListener).toHaveBeenCalledWith("beforeunload", expect.any(Function));
    const toast = await screen.findByText("已上传 1 个文件夹 · 2 个零散文件 · 3 首，正在扫描");
    expect(within(toast.closest("[role=status]") as HTMLElement).getByRole("link", { name: "查看" }).getAttribute("href")).toBe(`/settings/library/scans/${scanId}`);
    expect(backend.puts.sort()).toEqual(["Kind of Blue/CD1/01.flac", "Kind of Blue/cover.jpg", "a.mp3", "b.flac"]);
    // 结束后回到空的拖放区，目录仍是刚才选的。
    await waitFor(() => expect(screen.queryByRole("list", { name: "上传清单" })).toBeNull());
    expect(picker.value).toBe(writable.root_id);
    expect(api.requestsTo("GET", `${base}/targets`).length).toBeGreaterThan(0);
  });

  it("已有同名但内容不同的文件被跳过，结束后列出，可以关掉", async () => {
    const { user } = setup({ fileStates: { "Album/01.flac": "skipped", "Album/02.flac": "same" } });
    await chooseFolder(user, [inFolder("Album/01.flac"), inFolder("Album/02.flac"), inFolder("Album/03.flac")]);
    await user.click(await screen.findByRole("button", { name: /^上传 3 首/ }));

    expect(await screen.findByText("1 个文件因已有同名文件而未上传")).toBeTruthy();
    expect(screen.getByText("Album/01.flac")).toBeTruthy();
    expect(await screen.findByText("已上传 1 个文件夹 · 1 首，正在扫描")).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "关闭" }));
    expect(screen.queryByText("1 个文件因已有同名文件而未上传")).toBeNull();
  });

  it("文件失败后所在行显示重试，重试成功后结束", async () => {
    const { backend, user } = setup({ failFirstPut: true });
    await chooseFolder(user, [inFolder("Album/01.flac")]);
    await user.click(await screen.findByRole("button", { name: /^上传 1 首/ }));

    const retry = await screen.findByRole("button", { name: "重试 Album" });
    expect(screen.getByText("1 个失败")).toBeTruthy();
    await user.click(retry);
    expect(await screen.findByText("已上传 1 个文件夹 · 1 首，正在扫描")).toBeTruthy();
    expect(backend.puts).toEqual(["Album/01.flac", "Album/01.flac"]);
  });

  it("取消文件夹的请求失败时提示无法取消，这个文件夹接着上传", async () => {
    const { api, backend, user } = setup({ holdFirstPut: true });
    const reply = deferred<void>();
    api.on("DELETE", new RegExp(`^${base}/${batchId}/folders/`), async () => {
      await reply.promise;
      return jsonResponse(503, { error: { code: "database_unavailable", message: "数据库暂不可用" }, request_id: "r" });
    });
    await chooseFolder(user, [inFolder("Album/01.flac")]);
    await user.click(await screen.findByRole("button", { name: /^上传 1 首/ }));
    const cancel = await screen.findByRole("button", { name: "取消 Album" });
    await waitFor(() => expect(backend.puts).toHaveLength(1));
    await user.click(cancel);
    expect(cancel.getAttribute("aria-busy")).toBe("true");
    expect(screen.queryByText("已取消")).toBeNull();

    reply.resolve();
    expect(await screen.findByText("无法取消")).toBeTruthy();
    expect(await screen.findByText("已上传 1 个文件夹 · 1 首，正在扫描")).toBeTruthy();
    expect(backend.puts).toEqual(["Album/01.flac", "Album/01.flac"]);
  });

  it("取消的结果不明、服务端其实已经取消时，这个文件夹显示失败，还能再取消一次", async () => {
    const { api, backend, user } = setup({ holdFirstPut: true, failFirstPut: true });
    let cancels = 0;
    api.on("DELETE", new RegExp(`^${base}/${batchId}/folders/`), () => {
      cancels += 1;
      return cancels === 1 ? jsonResponse(503, { error: { code: "database_unavailable", message: "数据库暂不可用" }, request_id: "r" }) : jsonResponse(200, {});
    });
    await chooseFolder(user, [inFolder("Album/01.flac")]);
    await user.click(await screen.findByRole("button", { name: /^上传 1 首/ }));
    await waitFor(() => expect(backend.puts).toHaveLength(1));
    await user.click(screen.getByRole("button", { name: "取消 Album" }));
    expect(await screen.findByText("1 个失败")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试 Album" })).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "取消 Album" }));
    // 只有这一个文件夹：取消之后回到选择阶段。
    expect(await screen.findByRole("button", { name: "选择文件夹" })).toBeTruthy();
    expect(screen.queryByText("1 个失败")).toBeNull();
    expect(cancels).toBe(2);
  });

  it("最近上传显示目录、文件夹与零散文件数和结果", async () => {
    setup({
      recent: [
        { id: uuid(1), status: "finished", root_id: writable.root_id, root_name: "合成曲库", created_at: time, updated_at: time, finished_at: time, scan_id: scanId, scan_status: "succeeded", token_name: null, folder_names: ["Kind of Blue"], loose_count: 2, track_count: 3, failed_count: 0, skipped_count: 0 },
        { id: uuid(2), status: "finished", root_id: null, root_name: null, created_at: time, updated_at: time, finished_at: time, scan_id: null, scan_status: null, token_name: "下载机", folder_names: ["Album"], loose_count: 0, track_count: 1, failed_count: 0, skipped_count: 2 },
      ],
    });
    const table = within(await screen.findByRole("table", { name: "最近上传" }));
    const rows = table.getAllByRole("row").slice(1);
    expect(within(rows[0] as HTMLElement).getByText("合成曲库")).toBeTruthy();
    expect(within(rows[0] as HTMLElement).getByText("Kind of Blue、2 个零散文件")).toBeTruthy();
    expect(within(rows[0] as HTMLElement).getByText("已入库")).toBeTruthy();
    expect(within(rows[1] as HTMLElement).getByText("已移除的目录")).toBeTruthy();
    expect(within(rows[1] as HTMLElement).getByText("跳过 2 个")).toBeTruthy();
  });

  it("用访问令牌上传的批次在时间旁显示钥匙图标，读屏名带令牌名称", async () => {
    setup({
      recent: [
        { id: uuid(1), status: "finished", root_id: writable.root_id, root_name: "合成曲库", created_at: time, updated_at: time, finished_at: time, scan_id: null, scan_status: null, token_name: null, folder_names: ["网页"], loose_count: 0, track_count: 1, failed_count: 0, skipped_count: 0 },
        { id: uuid(2), status: "finished", root_id: writable.root_id, root_name: "合成曲库", created_at: time, updated_at: time, finished_at: time, scan_id: null, scan_status: null, token_name: "下载机", folder_names: ["脚本"], loose_count: 0, track_count: 1, failed_count: 0, skipped_count: 0 },
      ],
    });
    const table = within(await screen.findByRole("table", { name: "最近上传" }));
    const rows = table.getAllByRole("row").slice(1);
    expect(within(rows[0] as HTMLElement).queryByRole("img", { name: /访问令牌/ })).toBeNull();
    expect(within(rows[1] as HTMLElement).getByRole("img", { name: "通过访问令牌“下载机”上传" })).toBeTruthy();
  });

  it("建批次期间按钮显示提交中：再点不会建第二批，清空不可用，移除与拖放区都收起", async () => {
    const hold = deferred<void>();
    const { api, backend, user } = setup({ holdCreate: hold.promise });
    await chooseFolder(user, [inFolder("Album/01.flac"), inFolder("Album/02.flac")]);
    expect(screen.getByRole("button", { name: "移除 Album" })).toBeTruthy();
    const upload = screen.getByRole("button", { name: /^上传 2 首/ });
    await user.click(upload);

    await waitFor(() => expect(upload.getAttribute("aria-busy")).toBe("true"));
    expect(uploadQueue.snapshot().phase).toBe("starting");
    await user.click(upload);
    const clear = screen.getByRole<HTMLButtonElement>("button", { name: "清空" });
    expect(clear.disabled).toBe(true);
    expect(screen.queryByRole("button", { name: "移除 Album" })).toBeNull();
    expect(screen.queryByRole("button", { name: "选择文件夹" })).toBeNull();
    expect(within(screen.getByRole("list", { name: "上传清单" })).getByText("Album")).toBeTruthy();

    hold.resolve();
    expect(await screen.findByText("已上传 1 个文件夹 · 2 首，正在扫描")).toBeTruthy();
    expect(api.requestsTo("POST", base)).toHaveLength(1);
    expect(backend.puts.sort()).toEqual(["Album/01.flac", "Album/02.flac"]);
  });

  it("退出登录时清空上传清单与所选目录，顶部提示一并清掉", async () => {
    const { user, runtime } = setup();
    await chooseFolder(user, [inFolder("Album/01.flac")]);
    await user.click(screen.getByRole("button", { name: /^上传 1 首/ }));
    expect(await screen.findByText("已上传 1 个文件夹 · 1 首，正在扫描")).toBeTruthy();
    await chooseFolder(user, [inFolder("Next/01.flac")]);
    expect(uploadQueue.snapshot().groups).toHaveLength(1);

    await act(() => runtime.session.logout());
    await screen.findByRole("button", { name: "登录" });
    expect(screen.queryByText("已上传 1 个文件夹 · 1 首，正在扫描")).toBeNull();
    expect(screen.queryByRole("region", { name: "提示" })).toBeNull();
    expect(uploadQueue.snapshot()).toMatchObject({ phase: "selecting", groups: [], rootId: null });
  });
});
