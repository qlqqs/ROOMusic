import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { formatDateTime } from "../../../shared/lib/time";
import { archiveCreatedAt, restorePreview, restoreRequestedAt, uploadedBackup } from "../../../test/backup-restore-data";
import { failure } from "../../../test/catalog-data";
import { deferred } from "../../../test/deferred";
import { jsonResponse } from "../../../test/http";
import { renderBackup, restorePath, setupBackupApi } from "../../../test/render-backup";
import type { RestorePreviewDTO } from "../api/decoders";
import { RestoreDialog } from "./restore-dialog";

const storageKey = "roomusic:backup-restore";
const path = restorePath(uploadedBackup.name);
const dialog = () => within(screen.getByRole("dialog", { name: "恢复上传的备份？" }));
const confirm = () => dialog().getByRole<HTMLButtonElement>("button", { name: "恢复" });

function setup(overrides: Partial<RestorePreviewDTO> = {}) {
  const { api } = setupBackupApi({ backups: [uploadedBackup] });
  api.on("GET", path, () => jsonResponse(200, restorePreview(uploadedBackup, overrides)));
  const onRequested = vi.fn();
  const user = userEvent.setup();
  const render = () => renderBackup(<RestoreDialog file={uploadedBackup} onClose={vi.fn()} onRequested={onRequested} />);
  return { api, onRequested, render, user };
}

afterEach(() => {
  sessionStorage.removeItem(storageKey);
  vi.useRealTimers();
});

describe("恢复确认框", () => {
  it("检查期间停用确认按钮，读取预览后才可恢复", async () => {
    const { api, render, user } = setup();
    const preview = deferred<Response>();
    api.on("GET", path, () => preview.promise);
    render();
    expect(dialog().getByRole("status").textContent).toBe("正在检查备份文件…");
    expect(confirm().disabled).toBe(true);
    await user.click(confirm());
    expect(api.requestsTo("POST", path)).toHaveLength(0);

    preview.resolve(jsonResponse(200, restorePreview(uploadedBackup)));
    await dialog().findByText("与当前版本相同");
    expect(confirm().disabled).toBe(false);
    expect(api.requestsTo("GET", path)).toHaveLength(1);
  });

  it.each([
    [169, "与当前版本相同"],
    [168, "较早版本，恢复后自动升级"],
  ])("备份迁移版本为 %i 时说明版本关系与恢复后果", async (version, label) => {
    setup({ backup_migration: { version, rows: version } }).render();
    expect(await dialog().findByText(label)).toBeTruthy();
    expect(dialog().getByText("上传", { exact: true })).toBeTruthy();
    expect(dialog().getByText("10 B", { exact: true })).toBeTruthy();
    expect(dialog().getByText("恢复前会先备份当前数据，之后可以撤销。")).toBeTruthy();
    expect(dialog().getByText("应用会重新启动，所有人的播放都会中断。")).toBeTruthy();
    expect(confirm().disabled).toBe(false);
  });

  it.each([
    ["newer_version", 170, "更新的版本", /先把 ROOMusic 升级到相同或更新的版本/],
    ["permission", 169, "与当前版本相同", /没有重建数据库的权限.*请按部署说明在命令行恢复/],
  ] as const)("%s 阻止恢复，显示原因和下一步", async (blocked_reason, version, label, reason) => {
    const { api, render, user } = setup({ blocked_reason, backup_migration: { version, rows: version } });
    render();
    expect(await dialog().findByText(reason)).toBeTruthy();
    expect(dialog().getByText(label)).toBeTruthy();
    expect(dialog().queryByRole("figure")).toBeNull();
    expect(dialog().queryByText(/恢复前会先备份|所有人的播放都会中断/)).toBeNull();
    expect(confirm().disabled).toBe(true);
    await user.click(confirm());
    expect(api.requestsTo("POST", path)).toHaveLength(0);
  });

  it.each([
    [59, "1 分钟"],
    [60 * 60 - 1, "59 分钟"],
    [60 * 60, "1 小时"],
    [24 * 60 * 60 - 1, "23 小时"],
    [24 * 60 * 60, "1 天"],
    [(2 * 24 + 23) * 60 * 60, "2 天"],
  ])("归档距现在 %i 秒时，时间线取整为 %s", async (seconds, label) => {
    vi.setSystemTime(new Date(Date.parse(archiveCreatedAt) + seconds * 1000));
    setup().render();
    const timeline = await dialog().findByRole("figure", { name: `从 ${formatDateTime(archiveCreatedAt)} 到现在，这 ${label}的改动会被替换` });
    expect(within(timeline).getByText(`这 ${label}的改动会被替换`)).toBeTruthy();
  });

  it("确认发出 POST，202 后先记录本标签页请求，再调用 onRequested", async () => {
    const { api, render, onRequested, user } = setup();
    const reply = deferred<Response>();
    api.on("POST", path, () => reply.promise);
    const backupTime = formatDateTime(archiveCreatedAt);
    const expected = { name: uploadedBackup.name, backupTime, requestedAt: restoreRequestedAt };
    onRequested.mockImplementation(() => sessionStorage.getItem(storageKey));
    render();
    await dialog().findByText("与当前版本相同");
    await user.click(confirm());
    await waitFor(() => expect(confirm().getAttribute("aria-busy")).toBe("true"));
    expect(api.requestsTo("POST", path).map(({ body }) => body)).toEqual([undefined]);
    expect(sessionStorage.getItem(storageKey)).toBeNull();
    expect(onRequested).not.toHaveBeenCalled();

    reply.resolve(jsonResponse(202, { requested_at: restoreRequestedAt }));
    await waitFor(() => expect(onRequested).toHaveBeenCalledExactlyOnceWith({ backupTime, requestedAt: restoreRequestedAt }));
    expect(onRequested).toHaveReturnedWith(JSON.stringify(expected));
    expect(JSON.parse(sessionStorage.getItem(storageKey) ?? "null")).toEqual(expected);
  });

  it("POST 返回 409 backup_busy 时，错误留在对话框内并可再次确认", async () => {
    const { api, render, onRequested, user } = setup();
    const error = failure(409, "backup_busy", "已有备份正在进行。请稍后重试。");
    api.on("POST", path, () => jsonResponse(error.status, error.body));
    render();
    await dialog().findByText("与当前版本相同");
    await user.click(confirm());
    expect((await dialog().findByRole("alert")).textContent).toContain("已有备份正在进行。请稍后重试。");
    expect(confirm().disabled).toBe(false);
    expect(sessionStorage.getItem(storageKey)).toBeNull();
    expect(onRequested).not.toHaveBeenCalled();
  });
});
