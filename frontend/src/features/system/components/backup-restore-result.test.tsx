import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it } from "vitest";
import { formatDateTime } from "../../../shared/lib/time";
import { archiveCreatedAt, lastRestore, restoreRequestedAt, safetyBackup, uploadedBackup } from "../../../test/backup-restore-data";
import { renderBackup, restorePath, setupBackupApi } from "../../../test/render-backup";
import { BackupFilesSection } from "./backup-files-section";
import { BackupStatusSection } from "./backup-status-section";

const storageKey = "roomusic:backup-restore";
const backupTime = formatDateTime(archiveCreatedAt);
const success = `已恢复到 ${backupTime} 的备份`;

function storeRequest(requestedAt = restoreRequestedAt) {
  sessionStorage.setItem(storageKey, JSON.stringify({ name: uploadedBackup.name, backupTime, requestedAt }));
}

afterEach(() => sessionStorage.removeItem(storageKey));

describe("刷新后的恢复结果提示", () => {
  it("请求时间相符时只弹一次成功提示，撤销打开恢复前备份的确认框", async () => {
    const { api } = setupBackupApi({ backups: [safetyBackup, uploadedBackup], lastRestore: lastRestore("restored") });
    // 服务器可以用不同精度表达同一个时间点。
    storeRequest("2026-12-08T12:15:00.000Z");
    const user = userEvent.setup();
    const view = renderBackup(<BackupFilesSection />);
    expect(await screen.findByText(success, { exact: true })).toBeTruthy();
    expect(screen.getAllByText(success, { exact: true })).toHaveLength(1);
    expect(sessionStorage.getItem(storageKey)).toBeNull();

    await user.click(screen.getByRole("button", { name: "撤销" }));
    const dialog = await screen.findByRole("dialog", { name: `恢复 ${formatDateTime(safetyBackup.created_at)} 的备份？` });
    await within(dialog).findByText("与当前版本相同");
    expect(api.requestsTo("GET", restorePath(safetyBackup.name))).toHaveLength(1);
    expect(api.requestsTo("GET", restorePath(uploadedBackup.name))).toHaveLength(0);
    expect(api.requestsTo("POST", restorePath(safetyBackup.name))).toHaveLength(0);

    view.unmount();
    renderBackup(<BackupFilesSection />);
    await screen.findByRole("table", { name: "备份文件" });
    expect(screen.queryByText(success, { exact: true })).toBeNull();
  });

  it.each([
    ["rolled_back", "恢复失败，数据已退回恢复前的状态。"],
    ["failed", "恢复失败，数据没有改动。"],
  ] as const)("请求时间相符时报告 %s 的失败结果", async (result, message) => {
    setupBackupApi({ backups: [uploadedBackup], lastRestore: lastRestore(result) });
    storeRequest();
    renderBackup(<BackupFilesSection />);
    expect((await screen.findByRole("alert")).textContent).toContain(message);
    expect(screen.queryByRole("button", { name: "撤销" })).toBeNull();
    expect(sessionStorage.getItem(storageKey)).toBeNull();
  });

  it("请求时间不同，清除本标签页记录且不弹提示", async () => {
    setupBackupApi({ backups: [uploadedBackup], lastRestore: lastRestore("restored") });
    storeRequest("2026-12-08T12:14:00Z");
    renderBackup(<BackupFilesSection />);
    await screen.findByRole("table", { name: "备份文件" });
    await waitFor(() => expect(sessionStorage.getItem(storageKey)).toBeNull());
    expect(screen.queryByText(/已恢复到|恢复失败/)).toBeNull();
    expect(screen.queryByRole("button", { name: "撤销" })).toBeNull();
  });
});

describe("备份状态的最近恢复", () => {
  it.each([
    ["restored", "已恢复"],
    ["rolled_back", "失败，已退回"],
    ["failed", "失败"],
  ] as const)("显示 %s 的结果标签与归档时间", async (result, label) => {
    const last = lastRestore(result);
    setupBackupApi({ lastRestore: last });
    renderBackup(<BackupStatusSection />);
    const status = within(screen.getByRole("region", { name: "状态" }));
    expect(await status.findByText("最近恢复", { exact: true })).toBeTruthy();
    expect(status.getByText(label, { exact: true })).toBeTruthy();
    expect(status.getByText(`${backupTime} 的备份`, { exact: true })).toBeTruthy();
    expect(status.queryByText(`${formatDateTime(uploadedBackup.created_at)} 的备份`, { exact: true })).toBeNull();
  });

  it("从未恢复时省略最近恢复一行", async () => {
    setupBackupApi({ lastRestore: null });
    renderBackup(<BackupStatusSection />);
    const status = within(screen.getByRole("region", { name: "状态" }));
    await status.findByText("下次自动备份");
    expect(status.queryByText("最近恢复", { exact: true })).toBeNull();
  });
});
