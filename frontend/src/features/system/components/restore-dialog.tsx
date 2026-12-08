import { Power, ShieldCheck } from "lucide-react";
import { useState } from "react";
import { formatBytes } from "../../../shared/lib/bytes";
import { formatDateTime } from "../../../shared/lib/time";
import { useMessages } from "../../../shared/i18n";
import { Button, ConfirmDialog, FactList, FailureNotice, Notice, Skeleton } from "../../../shared/ui";
import type { BackupFileDTO, RestorePreviewDTO } from "../api/decoders";
import { useRequestRestore, useRestorePreview } from "../hooks/use-restore";
import { systemMessages } from "../messages";
import { backupSourceLabels } from "./backup-labels";
import styles from "./restore-dialog.module.css";

type Props = {
  /** 要恢复的备份；null 时对话框关闭。 */
  file: BackupFileDTO | null;
  onClose: () => void;
  /** 服务器已接受恢复请求（202），应用即将重新启动。 */
  onRequested: (request: { backupTime: string; requestedAt: string }) => void;
};

/**
 * 恢复确认：打开时先请服务器检查这份备份（读文件里的创建时间与版本），检查完才能确认。
 * 主体是一条时间线：左端备份时间，右端现在，中间的斜纹段是会被替换的这段时间。
 * 网页上不能恢复时（备份来自更新的版本、数据库用户没有建库权限）只说原因与下一步，确认按钮停用。
 */
export function RestoreDialog({ file, onClose, onRequested }: Props) {
  const m = useMessages(systemMessages);
  const preview = useRestorePreview(file?.name ?? null);
  const restore = useRequestRestore();
  const ready = preview.data !== undefined && preview.data.name === file?.name;
  const blocked = ready && preview.data.blocked_reason !== null;

  const close = () => {
    restore.reset();
    onClose();
  };
  const confirm = () => {
    if (!ready || blocked || file === null) return;
    const backupTime = formatDateTime(preview.data.created_at);
    restore.mutate({ name: file.name, backupTime }, { onSuccess: (response) => onRequested({ backupTime, requestedAt: response.data.requested_at }) });
  };

  const title = file === null ? "" : file.source === "uploaded" ? m.restoreUploadedTitle : m.restoreTitle(formatDateTime(file.created_at));

  return (
    <ConfirmDialog
      open={file !== null}
      title={title}
      confirmLabel={m.restoreConfirm}
      tone="danger"
      pending={restore.isPending}
      confirmDisabled={!ready || blocked}
      error={restore.isError ? <FailureNotice error={restore.error} context="write" /> : undefined}
      onConfirm={confirm}
      onCancel={close}
    >
      {file === null ? null : preview.isError ? (
        <FailureNotice error={preview.error} action={<Button onClick={() => void preview.refetch()}>{m.retry}</Button>} />
      ) : !ready ? (
        <Skeleton label={m.checkingBackup} lines={3} />
      ) : (
        <RestoreSummary file={file} preview={preview.data} />
      )}
    </ConfirmDialog>
  );
}

function RestoreSummary({ file, preview }: { file: BackupFileDTO; preview: RestorePreviewDTO }) {
  const m = useMessages(systemMessages);
  // 打开时的“现在”：对话框开着时不跟着走，避免数字跳动。
  const [now] = useState(() => new Date());
  const backup = preview.backup_migration.version;
  const current = preview.current_migration.version;
  const facts = [
    { label: m.source, value: backupSourceLabels[file.source] },
    { label: m.size, value: formatBytes(preview.size_bytes) },
    { label: m.version, value: backup > current ? m.versionNewer : backup < current ? m.versionOlder : m.versionSame },
  ];

  if (preview.blocked_reason !== null) {
    return (
      <div className={styles.summary}>
        <FactList items={facts} />
        <Notice tone="warning">{preview.blocked_reason === "newer_version" ? m.blockedNewer : m.blockedPermission}</Notice>
      </div>
    );
  }

  return (
    <div className={styles.summary}>
      <Timeline from={preview.created_at} now={now} />
      <FactList items={facts} />
      <ul className={styles.notes}>
        <li>
          <ShieldCheck size={16} aria-hidden="true" />
          {m.restoreNoteSafety}
        </li>
        <li>
          <Power size={16} aria-hidden="true" />
          {m.restoreNoteRestart}
        </li>
      </ul>
    </div>
  );
}

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

/** 会被替换的时长，取一个最大的整单位：不到 1 小时按分钟，不到 1 天按小时，其余按天。 */
function spanOf(from: string, now: Date): { unit: "minutes" | "hours" | "days"; count: number } {
  const ms = Math.max(0, now.getTime() - new Date(from).getTime());
  if (ms < HOUR) return { unit: "minutes", count: Math.max(1, Math.floor(ms / MINUTE)) };
  if (ms < DAY) return { unit: "hours", count: Math.floor(ms / HOUR) };
  return { unit: "days", count: Math.floor(ms / DAY) };
}

function Timeline({ from, now }: { from: string; now: Date }) {
  const m = useMessages(systemMessages);
  const { unit, count } = spanOf(from, now);
  const span = unit === "minutes" ? m.spanMinutes(count) : unit === "hours" ? m.spanHours(count) : m.spanDays(count);
  return (
    <figure className={styles.timeline} aria-label={m.timelineLabel(formatDateTime(from), span)}>
      <div className={styles.line} aria-hidden="true">
        <span className={styles.from} />
        <span className={styles.span} />
        <span className={styles.now} />
      </div>
      <figcaption className={styles.caption}>{m.replacedSpan(span)}</figcaption>
      <div className={styles.ends} aria-hidden="true">
        <span>
          <b>{m.backupTime}</b>
          {formatDateTime(from)}
        </span>
        <span>
          <b>{m.now}</b>
          {formatDateTime(now.toISOString())}
        </span>
      </div>
    </figure>
  );
}
