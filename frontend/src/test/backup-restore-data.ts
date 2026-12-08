import type { BackupFileDTO, LastRestoreDTO, RestorePreviewDTO } from "../features/system/api/decoders";

export const uploadedBackup: BackupFileDTO = {
  name: "roomusic-20261208-120000-uploaded.dump",
  source: "uploaded",
  created_at: "2026-12-08T12:00:00Z",
  size_bytes: 10,
};

export const safetyBackup: BackupFileDTO = {
  name: "roomusic-20261208-121500-pre-restore.dump",
  source: "pre_restore",
  created_at: "2026-12-08T12:15:00Z",
  size_bytes: 20,
};

export const archiveCreatedAt = "2026-12-07T08:00:00Z";
export const restoreRequestedAt = "2026-12-08T12:15:00Z";

export function restorePreview(file: BackupFileDTO, overrides: Partial<RestorePreviewDTO> = {}): RestorePreviewDTO {
  return {
    name: file.name,
    created_at: file.source === "uploaded" ? archiveCreatedAt : file.created_at,
    size_bytes: file.size_bytes,
    backup_migration: { version: 169, rows: 169 },
    current_migration: { version: 169, rows: 169 },
    blocked_reason: null,
    ...overrides,
  };
}

export function lastRestore(result: LastRestoreDTO["result"]): LastRestoreDTO {
  return {
    name: uploadedBackup.name,
    backup_created_at: archiveCreatedAt,
    requested_at: restoreRequestedAt,
    finished_at: "2026-12-08T12:16:00Z",
    result,
    reason: result === "restored" ? null : result === "rolled_back" ? "restore" : "safety_backup",
    safety_backup: result === "failed" ? null : safetyBackup.name,
  };
}
