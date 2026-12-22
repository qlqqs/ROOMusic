import { decode as d } from "../../../shared/api";

export const backupSources = ["scheduled", "manual", "pre_migration", "pre_restore", "pre_redo", "uploaded"] as const;
export type BackupSource = (typeof backupSources)[number];

export const backupDirectoryStates = ["ready", "missing", "not_writable"] as const;
export const backupFailureStages = ["directory", "prepare", "pg_dump", "verify", "publish"] as const;

/** 列表接口最多返回最近 500 份；total 是目录里的全部份数。 */
export const BACKUP_LIST_LIMIT = 500;

// 文件名由后端的命名规则限定（只有 ASCII 字母、数字、连字符与点），下载路径直接用它。
const backupName = d.string({ pattern: /^roomusic-[0-9]{8}-[0-9]{6}(-manual|-pre-migration-[1-9][0-9]{0,9}|-pre-restore|-pre-redo|-uploaded)?\.dump$/ });
const backupFileDecoder = d.object({
  name: backupName,
  source: d.oneOf(backupSources),
  created_at: d.timestamp(),
  size_bytes: d.integer({ min: 0 }),
});

// last_failure 只在它晚于最近一次成功时出现；next_scheduled_at 在调度没有启动时为 null。
const backupStatusDecoder = d.object({
  running: d.nullable(d.object({ source: d.oneOf(backupSources), started_at: d.timestamp() })),
  directory: d.oneOf(backupDirectoryStates),
  last_success_at: d.nullable(d.timestamp()),
  last_failure: d.nullable(d.object({ at: d.timestamp(), stage: d.oneOfOrOther(backupFailureStages), source: d.oneOf(backupSources) })),
  next_scheduled_at: d.nullable(d.timestamp()),
});

/** 保留天数与保留份数的取值范围；null 表示不限。 */
export const RETENTION_DAYS_RANGE = { min: 1, max: 3650 } as const;
export const RETENTION_COUNT_RANGE = { min: 1, max: 1000 } as const;

// 自动清理的规则：两项都是上限，null 表示不限。
const backupRetentionDecoder = d.object({
  keep_days: d.nullable(d.integer(RETENTION_DAYS_RANGE)),
  keep_count: d.nullable(d.integer(RETENTION_COUNT_RANGE)),
});

export const restoreResults = ["restored", "failed", "rolled_back"] as const;
export type RestoreResult = (typeof restoreResults)[number];

// 最近一次网页或命令行恢复：backup_created_at 是备份文件里记录的创建时间；restored 成功；failed 没有改动数据库；rolled_back 改动后失败、已用 safety_backup 退回。
// 恢复还在等待或进行时（应用此时不在服务）不会读到，所以 finished_at 总有值。safety_backup 是恢复前做的那份，没来得及做时为 null。
const lastRestoreDecoder = d.object({
  name: backupName,
  backup_created_at: d.timestamp(),
  requested_at: d.timestamp(),
  finished_at: d.nullable(d.timestamp()),
  result: d.oneOf(restoreResults),
  reason: d.nullable(d.string({ max: 64 })),
  safety_backup: d.nullable(backupName),
});

// retention 为 null：服务器读不到保存的规则（规则文件损坏），重新保存即可覆盖。
const backupOverviewDecoder = d.object({
  status: backupStatusDecoder,
  retention: d.nullable(backupRetentionDecoder),
  last_restore: d.nullable(lastRestoreDecoder),
  backups: d.array(backupFileDecoder, { max: BACKUP_LIST_LIMIT }),
  total: d.integer({ min: 0 }),
});

export const decodeBackupOverview = d.defineDecoder(backupOverviewDecoder);
export type BackupOverviewDTO = d.Infer<typeof backupOverviewDecoder>;
export type BackupStatusDTO = d.Infer<typeof backupStatusDecoder>;
export type BackupFileDTO = d.Infer<typeof backupFileDecoder>;
export type BackupRetentionDTO = d.Infer<typeof backupRetentionDecoder>;
export type LastRestoreDTO = d.Infer<typeof lastRestoreDecoder>;

// 迁移记录的最高版本与行数；没有迁移表时两者都是 0。
const migrationDecoder = d.object({ version: d.integer({ min: 0 }), rows: d.integer({ min: 0 }) });

export const restoreBlockedReasons = ["newer_version", "permission"] as const;

// GET /system/backups/{name}/restore：created_at 取备份文件里记录的创建时间（上传的文件不是上传时间）。
// blocked_reason 非 null 时网页上不能恢复：备份来自更新的版本，或数据库用户没有重建数据库的权限。
const restorePreviewDecoder = d.object({
  name: backupName,
  created_at: d.timestamp(),
  size_bytes: d.integer({ min: 0 }),
  backup_migration: migrationDecoder,
  current_migration: migrationDecoder,
  blocked_reason: d.nullable(d.oneOf(restoreBlockedReasons)),
});

export const decodeRestorePreview = d.defineDecoder(restorePreviewDecoder);
export type RestorePreviewDTO = d.Infer<typeof restorePreviewDecoder>;

// POST /system/backups/{name}/restore：202，应用随即停止服务并重新启动。
const restoreRequestedDecoder = d.object({ requested_at: d.timestamp() });
export const decodeRestoreRequested = d.defineDecoder(restoreRequestedDecoder);
export type RestoreRequestedDTO = d.Infer<typeof restoreRequestedDecoder>;

// POST /system/backups/uploads：上传会话与每块的上限（与音乐上传相同，32 MB）。
const backupUploadDecoder = d.object({ id: d.string({ min: 1, max: 64, pattern: /^[A-Za-z0-9_-]+$/ }), chunk_size: d.integer({ min: 1 }) });
export const decodeBackupUpload = d.defineDecoder(backupUploadDecoder);
export type BackupUploadDTO = d.Infer<typeof backupUploadDecoder>;

export const decodeBackupFile = d.defineDecoder(backupFileDecoder);

/** 一次最多删除的份数，与列表上限相同（全选正好不超过）。 */
export const BACKUP_DELETE_LIMIT = BACKUP_LIST_LIMIT;

// POST /system/backups/deletions：每个名字恰好在一个名单里。missing（名字不合规或已经不在）按成功处理，failed 是删除时目录报错的。
const backupNames = d.array(d.string({ max: 255 }), { max: BACKUP_DELETE_LIMIT });
const backupDeletionsDecoder = d.object({
  deleted: backupNames,
  missing: backupNames,
  failed: backupNames,
  overview: backupOverviewDecoder,
});

export const decodeBackupDeletions = d.defineDecoder(backupDeletionsDecoder);
export type BackupDeletionsDTO = d.Infer<typeof backupDeletionsDecoder>;

// PUT /system/backups/retention：不带确认而会删除文件时，服务器什么都不改，只回答将删除几份；否则已保存并按新规则清理，回答实际删除与没能删除的份数。
const retentionConfirmationDecoder = d.object({ confirmation_required: d.literal(true), deletions: d.integer({ min: 1 }) });
const retentionSavedDecoder = d.object({
  confirmation_required: d.literal(false),
  deleted: d.integer({ min: 0 }),
  failed: d.integer({ min: 0 }),
  overview: backupOverviewDecoder,
});
const retentionSaveTag = d.object({ confirmation_required: d.boolean() });

export type RetentionSaveDTO = d.Infer<typeof retentionConfirmationDecoder> | d.Infer<typeof retentionSavedDecoder>;

export const decodeRetentionSave = d.defineDecoder((input, path): RetentionSaveDTO =>
  retentionSaveTag(input, path).confirmation_required ? retentionConfirmationDecoder(input, path) : retentionSavedDecoder(input, path),
);

/** POST /system/backups：202 开始了一份手动备份，200 已有备份在进行（返回的是那一份的状态）。 */
const backupCommandDecoder = d.object({ status: backupStatusDecoder });

export const decodeBackupCommand = d.defineDecoder(backupCommandDecoder);
export type BackupCommandDTO = d.Infer<typeof backupCommandDecoder>;

// 开发构建没有注入版本号，两个字段都是 null。
const buildInfoDecoder = d.object({
  version: d.nullable(d.string({ pattern: /^\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$/ })),
  commit: d.nullable(d.string({ pattern: /^[0-9a-f]{40}$/ })),
});

export const decodeBuildInfo = d.defineDecoder(buildInfoDecoder);
export type BuildInfoDTO = d.Infer<typeof buildInfoDecoder>;

// 检查新版本（管理员，合同见 .trellis/spec/backend/update-check-contracts.md）。
// 开关关闭、部署关闭时 latest_version 与 release_url 为 null，update_available 恒为 false；开发构建 current_version 为 null。
// 与后端 buildinfo.ValidVersion 相同：各段不带前导零。
const semver = d.string({ pattern: /^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$/ });
const updateCheckDecoder = d.object({
  enabled: d.boolean(),
  forced_off: d.boolean(),
  current_version: d.nullable(semver),
  latest_version: d.nullable(semver),
  release_url: d.nullable(d.string({ min: 1, max: 2048, pattern: /^https:\/\/github\.com\// })),
  update_available: d.boolean(),
  last_attempt_at: d.nullable(d.timestamp()),
  last_success_at: d.nullable(d.timestamp()),
  last_error: d.nullable(d.string({ min: 1, max: 64 })),
});

export const decodeUpdateCheck = d.defineDecoder(updateCheckDecoder);
export type UpdateCheckDTO = d.Infer<typeof updateCheckDecoder>;

// 诊断报告与专辑整理报告（仅管理员）：整份原样交给管理员粘贴进 issue，界面不读其中字段。
// 这里只核对外形，结果是排版好的 JSON 文本；后端加字段不影响前端。
export type ReportText = { generatedAt: string; text: string };
export type DiagnosticsReport = ReportText;

const objectField = (input: unknown, path: string) => {
  if (typeof input !== "object" || input === null || Array.isArray(input)) throw new d.DecodeError(path, "应为对象");
  return input;
};
const arrayField = (input: unknown, path: string) => {
  if (!Array.isArray(input)) throw new d.DecodeError(path, "应为数组");
  return input;
};

const diagnosticsShape = d.object({
  generated_at: d.timestamp(),
  status: objectField,
  features: objectField,
  disks: arrayField,
  problem_logs: arrayField,
  logs: arrayField,
});

export const decodeDiagnosticsReport = d.defineDecoder((input, path): DiagnosticsReport => {
  const report = diagnosticsShape(input, path);
  return { generatedAt: report.generated_at, text: JSON.stringify(input, null, 2) };
});

const curationShape = d.object({
  generated_at: d.timestamp(),
  group_id: d.string({ min: 1 }),
  releases: arrayField,
});

export const decodeCurationReport = d.defineDecoder((input, path): ReportText => {
  const report = curationShape(input, path);
  return { generatedAt: report.generated_at, text: JSON.stringify(input, null, 2) };
});

