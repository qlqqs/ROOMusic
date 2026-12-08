import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { restorePreview, safetyBackup, uploadedBackup } from "../../../test/backup-restore-data";
import { failure } from "../../../test/catalog-data";
import { deferred } from "../../../test/deferred";
import { jsonResponse } from "../../../test/http";
import { backupsPath, renderBackup, restorePath, setupBackupApi } from "../../../test/render-backup";
import { BackupFilesSection } from "./backup-files-section";

const uploads = `${backupsPath}/uploads`;
const upload = `${uploads}/upload-1`;
const complete = `${upload}/complete`;
const importFile = new File(["0123456789"], "import.dump");

function setup() {
  const { api, data } = setupBackupApi({ backups: [safetyBackup] });
  api.on("POST", uploads, () => jsonResponse(201, { id: "upload-1", chunk_size: 4 }));
  api.on("DELETE", upload, () => new Response(null, { status: 204 }));

  // 保留 apiUpload 的进度与中止处理，由用例控制每块响应。
  const chunks: { method: string; path: string; size: number; reply: (status?: number) => void; progress: (loaded: number) => void; request: ChunkRequest }[] = [];
  class ChunkRequest extends EventTarget {
    upload = new EventTarget();
    status = 204;
    responseText = "";
    method = "";
    path = "";
    open(method: string, path: string) {
      this.method = method;
      this.path = path;
    }
    setRequestHeader() {}
    getResponseHeader() {
      return this.status === 204 ? null : "application/json";
    }
    abort = vi.fn(() => this.dispatchEvent(new Event("abort")));
    send(chunk: Blob) {
      chunks.push({
        method: this.method,
        path: this.path,
        size: chunk.size,
        reply: (status = 200) => {
          this.status = status;
          this.responseText = status === 204 ? "" : "null";
          this.dispatchEvent(new Event("load"));
        },
        progress: (loaded) => this.upload.dispatchEvent(new ProgressEvent("progress", { lengthComputable: true, loaded, total: chunk.size })),
        request: this,
      });
    }
  }
  vi.stubGlobal("XMLHttpRequest", ChunkRequest);
  const user = userEvent.setup();
  const render = async () => {
    const view = renderBackup(<BackupFilesSection />);
    await screen.findByRole("table", { name: "备份文件" });
    const input = view.container.querySelector<HTMLInputElement>('input[type="file"]');
    if (input === null) throw new Error("缺少备份文件输入框");
    return { input, dropZone: view.container.firstElementChild };
  };
  const nextChunk = async (index: number) => {
    await waitFor(() => expect(chunks).toHaveLength(index + 1));
    const chunk = chunks[index];
    if (chunk === undefined) throw new Error(`未收到上传分块 ${index}`);
    return chunk;
  };
  return { api, data, user, render, nextChunk, chunks };
}

const progress = () => screen.getByRole("progressbar", { name: "正在上传 import.dump" });
const restoreDialog = () => screen.findByRole("dialog", { name: "恢复上传的备份？" });

describe("备份上传", () => {
  it("首块收到合同约定的 204 空响应后继续发送下一块", async () => {
    const { user, render, nextChunk } = setup();
    const { input } = await render();
    await user.upload(input, importFile);
    const first = await nextChunk(0);
    await act(async () => { first.reply(204); });
    expect(screen.queryByRole("alert")?.textContent).toBeUndefined();
    expect((await nextChunk(1)).path).toBe(`${upload}?offset=4`);
  });

  it("逐块发送服务器指定的大小与偏移，累计进度，校验后刷新列表并打开上传文件的确认框", async () => {
    const { api, data, user, render, nextChunk, chunks } = setup();
    const verification = deferred<Response>();
    api.on("POST", complete, () => verification.promise);
    api.on("GET", restorePath(uploadedBackup.name), () => jsonResponse(200, restorePreview(uploadedBackup)));
    const { input } = await render();
    await user.upload(input, importFile);

    const first = await nextChunk(0);
    expect(api.requestsTo("POST", uploads).map(({ body }) => body)).toEqual([{ size_bytes: 10 }]);
    expect(progress().getAttribute("aria-valuetext")).toBe("0%");
    act(() => first.progress(2));
    expect(progress().getAttribute("aria-valuetext")).toBe("20%");
    expect(chunks).toHaveLength(1);
    // 用有 JSON 体的成功响应独立验证分块流程。204 的传输合同由上一用例与浏览器验证。
    act(() => first.reply());

    const second = await nextChunk(1);
    act(() => second.progress(2));
    expect(progress().getAttribute("aria-valuetext")).toBe("60%");
    expect(chunks).toHaveLength(2);
    act(() => second.reply());

    const third = await nextChunk(2);
    expect(chunks.map(({ method, path, size }) => ({ method, path, size }))).toEqual([
      { method: "PUT", path: `${upload}?offset=0`, size: 4 },
      { method: "PUT", path: `${upload}?offset=4`, size: 4 },
      { method: "PUT", path: `${upload}?offset=8`, size: 2 },
    ]);
    expect(api.requestsTo("POST", complete)).toHaveLength(0);
    act(() => third.reply());
    await screen.findByText("正在校验", { exact: true });
    expect(progress().getAttribute("aria-valuetext")).toBe("100%");
    expect(screen.queryByRole("dialog")).toBeNull();

    data.backups = [uploadedBackup, ...data.backups];
    verification.resolve(jsonResponse(200, uploadedBackup));
    const dialog = await restoreDialog();
    await within(dialog).findByText("与当前版本相同");
    expect(api.requestsTo("POST", complete)).toHaveLength(1);
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(2);
    expect(api.requestsTo("GET", restorePath(uploadedBackup.name))).toHaveLength(1);
    expect(screen.queryByRole("progressbar")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(within(screen.getByRole("table", { name: "备份文件" })).getByText("上传", { exact: true })).toBeTruthy();
  });

  it("取消进行中的分块时中止 XHR 并 DELETE，不校验或发布", async () => {
    const { api, user, render, nextChunk, chunks } = setup();
    const { input } = await render();
    await user.upload(input, importFile);
    const first = await nextChunk(0);
    await user.click(screen.getByRole("button", { name: "取消上传" }));
    expect(first.request.abort).toHaveBeenCalledOnce();
    expect(api.requestsTo("DELETE", upload)).toHaveLength(1);
    expect(api.requestsTo("POST", complete)).toHaveLength(0);
    expect(chunks).toHaveLength(1);
    expect(screen.queryByRole("progressbar")).toBeNull();
    expect(screen.queryByText("无法上传备份")).toBeNull();
  });

  it("创建会话期间取消，收到迟到的 201 后删除会话且不发送分块", async () => {
    const { api, user, render, chunks } = setup();
    const created = deferred<Response>();
    api.on("POST", uploads, () => created.promise);
    const { input } = await render();
    await user.upload(input, importFile);
    expect(api.requestsTo("POST", uploads)).toHaveLength(1);
    await user.click(screen.getByRole("button", { name: "取消上传" }));

    await act(async () => { created.resolve(jsonResponse(201, { id: "upload-1", chunk_size: 4 })); });
    expect(api.requestsTo("DELETE", upload)).toHaveLength(1);
    expect(api.requestsTo("POST", complete)).toHaveLength(0);
    expect(chunks).toHaveLength(0);
  });

  it("校验返回 422 invalid_backup 时弹出错误，文件列表保持原样", async () => {
    const { api, user, render, nextChunk } = setup();
    const invalid = failure(422, "invalid_backup", "这不是可用的 ROOMusic 备份。");
    api.on("POST", complete, () => jsonResponse(invalid.status, invalid.body));
    const { input } = await render();
    await user.upload(input, new File(["bad"], "invalid.dump"));
    const first = await nextChunk(0);
    act(() => first.reply());
    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("无法上传备份")).toBeTruthy();
    expect(within(alert).getByText("这不是可用的 ROOMusic 备份。")).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(screen.queryByRole("progressbar")).toBeNull();
    expect(api.requestsTo("GET", backupsPath)).toHaveLength(1);
  });

  it("可把文件拖到备份区，松开后用同一套上传流程", async () => {
    const { api, render, nextChunk } = setup();
    const { dropZone } = await render();
    if (dropZone === null) throw new Error("缺少备份拖放区");
    const dataTransfer = { types: ["Files"], files: [importFile], dropEffect: "none" };
    expect(fireEvent.dragEnter(dropZone, { dataTransfer })).toBe(false);
    expect(fireEvent.dragOver(dropZone, { dataTransfer })).toBe(false);
    expect(dataTransfer.dropEffect).toBe("copy");
    expect(api.requestsTo("POST", uploads)).toHaveLength(0);
    expect(fireEvent.drop(dropZone, { dataTransfer })).toBe(false);
    await nextChunk(0);
    expect(api.requestsTo("POST", uploads).map(({ body }) => body)).toEqual([{ size_bytes: 10 }]);
    expect(progress()).toBeTruthy();
  });
});
