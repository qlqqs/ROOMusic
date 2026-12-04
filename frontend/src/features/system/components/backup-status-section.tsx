import { DatabaseBackup } from "lucide-react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { formatDateTime, UNKNOWN_TIME } from "../../../shared/lib/time";
import { Button, FailureNotice, Notice, QueryContent, SettingRow, SettingsGroup, Skeleton } from "../../../shared/ui";
import type { BackupStatusDTO, BuildInfoDTO } from "../api/decoders";
import { useBackupOverview } from "../hooks/use-backup-overview";
import { useBuildInfo } from "../hooks/use-build-info";
import { useStartBackup } from "../hooks/use-start-backup";
import styles from "./backup-status-section.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { systemMessages } from "../messages";

const versionText = (info: BuildInfoDTO | undefined) => (info === undefined ? UNKNOWN_TIME : (info.version ?? messagesFor(systemMessages).devBuild));

/**
 * 备份页的“状态”卡片：最近一次成功、下次自动备份与版本各一行（值靠右），标题行右侧是“立即备份”。
 * 任何来源的备份（定时、迁移前）正在进行时按钮都显示忙碌，点击不发请求；备份目录不可用或最近一次失败时各用一句话提示。
 * 另一个进程正在备份（409 backup_busy）不是错误，只用一句普通提示；其他写失败照常显示错误与“重试”。
 */
export function BackupStatusSection() {
  const m = useMessages(systemMessages);
  const overview = useBackupOverview();
  const version = useBuildInfo();
  const start = useStartBackup();

  const running = overview.data?.status.running != null;
  const busy = start.isPending || running;
  const begin = () => start.mutate();
  const otherBackupRunning = start.isError && isHttpFailure(failureOf(start.error), 409, "backup_busy");

  return (
    <SettingsGroup
      title={m.status}
      action={
        <Button icon={<DatabaseBackup size={16} />} busy={busy} onClick={begin}>
          {busy ? m.backingUp : m.backupNow}
        </Button>
      }
      footer={
        <>
          {version.isError ? <FailureNotice error={version.error} action={<Button onClick={() => void version.refetch()}>{m.retry}</Button>} /> : null}
          {otherBackupRunning ? <Notice tone="info">{m.backupBusy}</Notice> : null}
          {start.isError && !otherBackupRunning ? (
            <FailureNotice error={start.error} context="write" action={<Button onClick={begin}>{m.retry}</Button>} />
          ) : null}
        </>
      }
    >
      <QueryContent query={overview} loading={<Skeleton label={m.loadingStatus} lines={2} />}>
        {(data) => (
          <>
            <SettingRow label={m.lastSuccess} plainLabel>
              <span className={styles.value}>{data.status.last_success_at === null ? m.none : formatDateTime(data.status.last_success_at)}</span>
            </SettingRow>
            <SettingRow label={m.nextBackup} plainLabel>
              <span className={styles.value}>{data.status.next_scheduled_at === null ? UNKNOWN_TIME : formatDateTime(data.status.next_scheduled_at)}</span>
            </SettingRow>
            <SettingRow label={m.version} plainLabel>
              <span className={styles.value}>{versionText(version.data)}</span>
            </SettingRow>
            <StatusWarning status={data.status} />
          </>
        )}
      </QueryContent>
    </SettingsGroup>
  );
}

/** 目录不可用时备份一定会失败，只说目录；目录正常而最近一次失败时说一句（正在备份时不提示，结果马上就有）。 */
function StatusWarning({ status }: { status: BackupStatusDTO }) {
  const m = useMessages(systemMessages);
  if (status.directory !== "ready") return <Notice tone="warning">{m.dirNotWritable}</Notice>;
  if (status.last_failure === null || status.running !== null) return null;
  return <Notice tone="warning">{m.backupFailedAt(formatDateTime(status.last_failure.at))}</Notice>;
}
