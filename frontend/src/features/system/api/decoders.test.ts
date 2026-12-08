import { describe, expect, it } from "vitest";
import { lastRestore, restorePreview, uploadedBackup } from "../../../test/backup-restore-data";
import { sampleBody } from "../../../test/api-samples";
import { withValue, without } from "../../../test/mutate";
import { systemDataOf } from "../../../test/system-data";
import {
  decodeBackupDeletions, decodeBackupFile, decodeBackupOverview, decodeBackupUpload, decodeDiagnosticsReport,
  decodeRestorePreview, decodeRetentionSave, decodeUpdateCheck,
} from "./decoders";

function overview() {
  const data = systemDataOf();
  return { status: data.status, retention: data.retention, last_restore: data.lastRestore, backups: data.backups, total: data.backups.length };
}

describe("备份 Overview 与清理规则解码", () => {
  it("保留两个上限，null规则表示读不到设置", () => {
    const value = overview();
    expect(decodeBackupOverview(value)).toEqual(value);
    expect(decodeBackupOverview({ ...value, retention: null }).retention).toBeNull();
    expect(decodeBackupOverview({ ...value, retention: { keep_days: null, keep_count: null } }).retention).toEqual({ keep_days: null, keep_count: null });
  });
  it("拒绝缺失规则字段而非当成不限", () => {
    expect(() => decodeBackupOverview(without(overview(), ["retention"]))).toThrow();
    expect(() => decodeBackupOverview(without(overview(), ["retention", "keep_days"]))).toThrow();
    expect(() => decodeBackupOverview(without(overview(), ["retention", "keep_count"]))).toThrow();
  });
  it.each([
    ["keep_days", 0], ["keep_days", 3651], ["keep_days", 1.5], ["keep_days", "3"],
    ["keep_count", 0], ["keep_count", 1001], ["keep_count", 1.5], ["keep_count", false],
  ])("拒绝规则%s=%s", (field, value) => {
    expect(() => decodeBackupOverview(withValue(overview(), ["retention", field], value))).toThrow();
  });
});

describe("恢复与上传解码", () => {
  it.each([null, "newer_version", "permission"] as const)("保留预览的 blocked_reason=%s 与归档创建时间", (blocked_reason) => {
    const preview = restorePreview(uploadedBackup, { blocked_reason });
    expect(decodeRestorePreview(preview)).toEqual(preview);
  });

  it("拒绝缺失或未知的 blocked_reason", () => {
    const preview = restorePreview(uploadedBackup);
    expect(() => decodeRestorePreview(without(preview, ["blocked_reason"]))).toThrow("blocked_reason");
    expect(() => decodeRestorePreview({ ...preview, blocked_reason: "unknown" })).toThrow("blocked_reason");
  });

  it.each(["restored", "rolled_back", "failed"] as const)("Overview 保留最近恢复的 %s 结果", (result) => {
    const last = lastRestore(result);
    expect(decodeBackupOverview({ ...overview(), last_restore: last }).last_restore).toEqual(last);
  });

  it("无恢复记录是 null，last_restore 仍为必填", () => {
    expect(decodeBackupOverview(overview()).last_restore).toBeNull();
    expect(() => decodeBackupOverview(without(overview(), ["last_restore"]))).toThrow("last_restore");
  });

  it.each(["backup_created_at", "safety_backup"])("有恢复记录时 %s 必填", (field) => {
    const value = { ...overview(), last_restore: lastRestore("failed") };
    expect(() => decodeBackupOverview(without(value, ["last_restore", field]))).toThrow(field);
  });

  it.each([
    uploadedBackup,
    { ...uploadedBackup, name: "roomusic-20261208-120000-pre-redo.dump", source: "pre_redo" },
  ])("保留 $source 来源和对应的文件名后缀", (file) => {
    expect(decodeBackupFile(file)).toEqual(file);
    expect(decodeBackupOverview({ ...overview(), backups: [file], total: 1 }).backups).toEqual([file]);
  });

  it("保留上传会话 ID 和服务器指定的分块大小", () => {
    const upload = { id: "upload_1-a", chunk_size: 33_554_432 };
    expect(decodeBackupUpload(upload)).toEqual(upload);
  });

  it.each([
    { id: "", chunk_size: 4 }, { id: "a/b", chunk_size: 4 }, { id: "upload_1", chunk_size: 0 },
    { id: "upload_1", chunk_size: 4.5 }, { id: "upload_1" },
  ])("拒绝非法上传会话 %j", (upload) => {
    expect(() => decodeBackupUpload(upload)).toThrow();
  });
});

describe("批量删除解码", () => {
  const value = () => ({ deleted: ["roomusic-20260101-120000.dump"], missing: ["not-a-backup"], failed: [], overview: overview() });
  it("保留三种名单和删除后的Overview", () => expect(decodeBackupDeletions(value())).toEqual(value()));
  it.each(["deleted", "missing", "failed", "overview"])("拒绝缺失%s", (field) => {
    expect(() => decodeBackupDeletions(without(value(), [field]))).toThrow();
  });
  it("拒绝非字符串名单和超过500个名字", () => {
    expect(() => decodeBackupDeletions({ ...value(), deleted: [123] })).toThrow();
    expect(() => decodeBackupDeletions({ ...value(), failed: Array.from({ length: 501 }, () => "backup") })).toThrow();
  });
});

describe("保存规则判别联合解码", () => {
  it("只需确认时无需Overview，保存成功时保留实际数量", () => {
    const required = { confirmation_required: true, deletions: 3 };
    const saved = { confirmation_required: false, deleted: 2, failed: 1, overview: overview() };
    expect(decodeRetentionSave(required)).toEqual(required);
    expect(decodeRetentionSave(saved)).toEqual(saved);
  });
  it.each([
    {}, { confirmation_required: "true", deletions: 3 }, { confirmation_required: true, deletions: 0 },
    { confirmation_required: true, deletions: 1.5 }, { confirmation_required: false, deleted: 0, failed: 0 },
    { confirmation_required: false, deleted: -1, failed: 0, overview: overview() },
    { confirmation_required: false, deleted: 0, failed: "1", overview: overview() },
  ])("拒绝缺字段、错误判别或非法数量：%j", (value) => expect(() => decodeRetentionSave(value)).toThrow());
});

describe("诊断报告解码", () => {
  const report = sampleBody("diagnostics/admin");

  it("保留生成时间，将整个响应排版为 JSON 文本", () => {
    expect(decodeDiagnosticsReport(report)).toEqual({
      generatedAt: "2026-01-01T00:00:02Z",
      text: JSON.stringify(report, null, 2),
    });
  });

  it.each(["generated_at", "status", "features", "disks", "problem_logs", "logs"])("拒绝缺失 %s", (field) => {
    expect(() => decodeDiagnosticsReport(without(report, [field]))).toThrow(field);
  });

  it.each([["generated_at", "昨天"], ["status", []], ["features", null], ["disks", {}], ["problem_logs", {}], ["logs", null]])("拒绝格式不符的 %s", (field, value) => {
    expect(() => decodeDiagnosticsReport(withValue(report, [field], value))).toThrow(field);
  });
});

describe("新版本检查解码", () => {
  const status = sampleBody("update-check/status");

  it.each(["status", "no-update", "disabled", "forced-off", "failed"])("接受 %s 样本", (name) => {
    const sample = sampleBody(`update-check/${name}`);
    expect(decodeUpdateCheck(sample)).toEqual(sample);
  });

  it.each([
    ["release_url", "https://example.invalid/releases/tag/v0.8.14"],
    ["release_url", "https://github.com.example.invalid/releases/tag/v0.8.14"],
    ["current_version", "dev"],
    ["latest_version", "0.8"],
    ["latest_version", "0.08.14"],
  ])("拒绝非法的 %s=%s", (field, value) => {
    expect(() => decodeUpdateCheck(withValue(status, [field], value))).toThrow(field);
  });
});
