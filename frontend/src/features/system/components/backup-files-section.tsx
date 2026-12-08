import { Download, History, MoreHorizontal, Trash2, Upload, X } from "lucide-react";
import { type DragEvent, useEffect, useRef, useState } from "react";
import { formatBytes } from "../../../shared/lib/bytes";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, type Column, ConfirmDialog, DataTable, FailureNotice, failureToast, MenuButton, Meter, Notice, QueryContent, SettingsGroup, Skeleton, ToastButton, useToast, VisuallyHidden } from "../../../shared/ui";
import { BACKUP_LIST_LIMIT, type BackupFileDTO, type LastRestoreDTO } from "../api/decoders";
import { backupDownloadPath } from "../api/endpoints";
import { useBackupOverview } from "../hooks/use-backup-overview";
import { isBackupNotFound, useDeleteBackup } from "../hooks/use-delete-backup";
import { useDeleteBackups } from "../hooks/use-delete-backups";
import { type BackupUploadState, useBackupUpload } from "../hooks/use-backup-upload";
import { forgetRestoreRequest, pendingRestoreRequest } from "../lib/restore-handoff";
import { RestoreDialog } from "./restore-dialog";
import { RestoreWaiting } from "./restore-waiting";
import { backupSourceLabels } from "./backup-labels";
import {
  backupDeleteMessages,
  deletedManyAnnouncement,
  deleteManyFailedTitle,
  deleteManyTitle,
  selectedCountText,
} from "./backup-messages";
import styles from "./backup-files-section.module.css";
import { useMessages } from "../../../shared/i18n";
import { systemMessages } from "../messages";

const noBackups: readonly BackupFileDTO[] = [];

/**
 * 下载备份：下载是直链，交给浏览器下载（附件响应），不经过 JSON 请求。一次下载多份时逐个触发，
 * 浏览器可能先询问是否允许这个网站下载多个文件。
 */
function downloadBackups(files: readonly BackupFileDTO[]) {
  for (const file of files) {
    const link = document.createElement("a");
    link.href = backupDownloadPath(file.name);
    link.download = "";
    document.body.append(link);
    link.click();
    link.remove();
  }
}

/**
 * 备份页的“备份文件”卡片：最新的在前，最多列出最近 500 份。与状态区段共用同一个查询。
 * 全选是表头的复选框（部分勾选时半选）；表格上方的操作条一直在：没有勾选时写共几份，勾选后换成已选几份与下载、删除…，高度不变，表格不跳动。每行的下载与删除在行尾的“更多”菜单里。
 * 窄容器里表头是隐藏的，全选改放在操作条上（两个全选同一时刻只显示一个）。勾选按文件名记，列表变化后已经不在的自动去掉。
 * 删除成功后被删的行已经不在，焦点回到区段标题，结果只告诉读屏。已经不在的备份（404 或 missing）按删除成功处理。
 * 恢复是每行菜单的第一项；区头的上传按钮或把文件拖到卡片上可以上传一份备份，进度是卡片顶部的一行，传完直接打开它的恢复确认。
 * 发起恢复后整屏等待，应用重新启动后页面刷新，这里认出是本标签页发起的那次，用顶部提示报告结果，成功时可以撤销（恢复恢复前的那份）。
 */
export function BackupFilesSection() {
  const m = useMessages(systemMessages);
  const overview = useBackupOverview();
  const remove = useDeleteBackup();
  const removeMany = useDeleteBackups();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const focusHeadingOnClose = useRef(false);
  const [selected, setSelected] = useState<ReadonlySet<string>>(() => new Set());
  const [removing, setRemoving] = useState<BackupFileDTO | null>(null);
  const [removingMany, setRemovingMany] = useState(false);
  const [failedNames, setFailedNames] = useState<readonly string[]>([]);
  const [announcement, setAnnouncement] = useState("");
  const [restoring, setRestoring] = useState<BackupFileDTO | null>(null);
  const [waitingFor, setWaitingFor] = useState<{ backupTime: string; requestedAt: string } | null>(null);
  const [dragging, setDragging] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const toast = useToast();
  const upload = useBackupUpload({
    onUploaded: (file) => setRestoring(file),
    onFailed: (error) => toast.show(failureToast(error, { title: m.uploadFailedTitle, context: "write", key: "backup-upload" })),
  });

  const backups = overview.data?.backups ?? noBackups;
  useRestoreResultToast(overview.data?.last_restore, backups, setRestoring);
  const chosen = backups.filter((file) => selected.has(file.name));
  const dialogOpen = removing !== null || removingMany;

  // 列表变化（轮询、删除、保存清理规则后的清理）后，去掉已经不在列表里的勾选：在渲染时按上一次见到的列表比较，不另起一次提交。
  const [listedBackups, setListedBackups] = useState(backups);
  if (listedBackups !== backups) {
    setListedBackups(backups);
    const listed = new Set(backups.map((file) => file.name));
    const kept = [...selected].filter((name) => listed.has(name));
    if (kept.length !== selected.size) setSelected(new Set(kept));
  }

  useEffect(() => {
    // 对话框的清理先把焦点还给打开它的控件；删除后那个控件（被删的行、“删除所选”）已经不在，这里再把焦点带到标题。
    if (!dialogOpen && focusHeadingOnClose.current) {
      focusHeadingOnClose.current = false;
      headingRef.current?.focus();
    }
  }, [dialogOpen]);

  const toggle = (name: string, checked: boolean) =>
    setSelected((previous) => {
      const next = new Set(previous);
      if (checked) next.add(name);
      else next.delete(name);
      return next;
    });

  const closeAfterDelete = (text: string) => {
    focusHeadingOnClose.current = true;
    setAnnouncement(text);
  };

  const confirmRemove = () => {
    if (removing === null) return;
    setAnnouncement("");
    remove.mutate(removing.name, {
      onSuccess: () => {
        closeAfterDelete(m.deleted);
        setRemoving(null);
      },
      onError: (error) => {
        if (!isBackupNotFound(error)) return;
        closeAfterDelete("");
        setRemoving(null);
      },
    });
  };

  const confirmRemoveMany = () => {
    const names = chosen.map((file) => file.name);
    if (names.length === 0) return;
    setAnnouncement("");
    removeMany.mutate(names, {
      onSuccess: (response) => {
        const { deleted, missing, failed } = response.data;
        const done = new Set([...deleted, ...missing]);
        setSelected((previous) => new Set([...previous].filter((name) => !done.has(name))));
        setFailedNames(failed);
        if (failed.length > 0) return;
        closeAfterDelete(deletedManyAnnouncement(done.size));
        setRemovingMany(false);
      },
    });
  };

  // 部分失败后对话框留着：只列出、只重试还勾选着的那几份。
  const stillFailed = chosen.filter((file) => failedNames.includes(file.name));

  const selectAll = (all: boolean) => setSelected(all ? new Set(backups.map((file) => file.name)) : new Set());
  const askRemoveMany = () => {
    removeMany.reset();
    setFailedNames([]);
    setRemovingMany(true);
  };

  const columns: Column<BackupFileDTO>[] = [
    {
      id: "select",
      header: m.select,
      headerContent: (
        <span className={styles.headSelectAll}>
          <SelectAll total={backups.length} count={chosen.length} label={m.selectAll} labelHidden onChange={selectAll} />
        </span>
      ),
      hideLabelWhenStacked: true,
      cell: (file) => (
        <label className={styles.check}>
          <input type="checkbox" checked={selected.has(file.name)} onChange={(event) => toggle(file.name, event.target.checked)} />
          <VisuallyHidden>{m.selectBackup(formatDateTime(file.created_at))}</VisuallyHidden>
        </label>
      ),
    },
    { id: "time", header: m.time, rowHeader: true, nowrap: true, width: "38%", cell: (file) => formatDateTime(file.created_at) },
    { id: "source", header: m.source, nowrap: true, width: "32%", cell: (file) => backupSourceLabels[file.source] },
    { id: "size", header: m.size, numeric: true, nowrap: true, cell: (file) => formatBytes(file.size_bytes) },
    {
      id: "actions",
      header: m.actions,
      headerContent: <VisuallyHidden>{m.actions}</VisuallyHidden>,
      hideLabelWhenStacked: true,
      besideRowHeader: true,
      cell: (file) => (
        <MenuButton
          iconOnly
          icon={<MoreHorizontal size={18} />}
          label={m.backupActions(formatDateTime(file.created_at))}
          actions={[
            { id: "restore", label: m.restoreEllipsis, icon: <History size={16} />, onSelect: () => setRestoring(file) },
            { id: "download", label: m.download, icon: <Download size={16} />, onSelect: () => downloadBackups([file]) },
            {
              id: "delete",
              label: m.deleteEllipsis,
              icon: <Trash2 size={16} />,
              danger: true,
              onSelect: () => {
                remove.reset();
                setRemoving(file);
              },
            },
          ]}
        />
      ),
    },
  ];

  const uploading = upload.state.phase !== "idle";
  const pickFile = (files: FileList | null) => {
    const file = files?.[0];
    if (file !== undefined) void upload.start(file);
  };
  const carriesFiles = (event: DragEvent) => event.dataTransfer.types.includes("Files");
  const dropProps = {
    onDragEnter: (event: DragEvent) => {
      if (!carriesFiles(event) || uploading) return;
      event.preventDefault();
      setDragging(true);
    },
    onDragOver: (event: DragEvent) => {
      if (!carriesFiles(event) || uploading) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "copy";
    },
    onDragLeave: (event: DragEvent) => {
      if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDragging(false);
    },
    onDrop: (event: DragEvent) => {
      if (!carriesFiles(event)) return;
      event.preventDefault();
      setDragging(false);
      if (!uploading) pickFile(event.dataTransfer.files);
    },
  };

  return (
    <div className={styles.dropZone} data-dragging={dragging ? "" : undefined} {...dropProps}>
      <SettingsGroup
        title={m.backupFiles}
        headingRef={headingRef}
        action={
          <>
            <Button variant="icon" icon={<Upload size={16} />} label={m.uploadBackup} tooltip={m.uploadBackup} disabled={uploading} onClick={() => fileInputRef.current?.click()} />
            <input
              ref={fileInputRef}
              type="file"
              accept=".dump"
              hidden
              onChange={(event) => {
                pickFile(event.target.files);
                event.target.value = "";
              }}
            />
          </>
        }
        footer={overview.data !== undefined && overview.data.total > overview.data.backups.length ? <p className={styles.note}>{m.onlyRecent(BACKUP_LIST_LIMIT)}</p> : null}
      >
        {upload.state.phase === "idle" ? null : <UploadStrip state={upload.state} onCancel={upload.cancel} />}
        <QueryContent query={overview} loading={<Skeleton label={m.loadingFiles} lines={3} />}>
          {(data) =>
            data.backups.length === 0 ? (
              <p>{m.noBackups}</p>
            ) : (
              <>
                {/* 操作条一直在（勾选前后高度相同）；窄容器里带着全选。 */}
                <div className={styles.bulk} data-empty={chosen.length === 0 ? "" : undefined}>
                  <span className={styles.barSelectAll}>
                    <SelectAll total={data.backups.length} count={chosen.length} label={m.selectAll} onChange={selectAll} />
                  </span>
                  {chosen.length === 0 ? (
                    <span className={styles.total}>{m.backupCount(data.backups.length)}</span>
                  ) : (
                    <>
                      <span className={styles.selectedCount}>{selectedCountText(chosen.length)}</span>
                      <span className={styles.bulkActions}>
                        <Button icon={<Download size={16} />} onClick={() => downloadBackups(chosen)}>
                          <span>
                            {m.download}<VisuallyHidden>{m.selectedBackups(chosen.length)}</VisuallyHidden>
                          </span>
                        </Button>
                        <span className={styles.danger}>
                          <Button icon={<Trash2 size={16} />} onClick={askRemoveMany}>
                            <span>
                              {m.delete}<VisuallyHidden>{m.selectedBackups(chosen.length)}</VisuallyHidden>…
                            </span>
                          </Button>
                        </span>
                      </span>
                    </>
                  )}
                </div>
                <div className={styles.table}>
                  <DataTable caption={m.backupFiles} columns={columns} rows={data.backups} rowKey={(file) => file.name} />
                </div>
              </>
            )
          }
        </QueryContent>
      </SettingsGroup>
      <div className={styles.dropHint} aria-hidden="true">
        <Upload size={24} />
        {m.dropToUpload}
      </div>
      <VisuallyHidden>
        <span role="status">{announcement}</span>
      </VisuallyHidden>
      <ConfirmDialog
        open={removing !== null}
        title={removing === null ? "" : m.deleteOneTitle(formatDateTime(removing.created_at))}
        confirmLabel={m.delete}
        pending={remove.isPending}
        error={
          remove.isError && !isBackupNotFound(remove.error) ? (
            <FailureNotice error={remove.error} context="write" messages={backupDeleteMessages()} />
          ) : undefined
        }
        onConfirm={confirmRemove}
        onCancel={() => setRemoving(null)}
      >
        <p>{m.deleteWarning}</p>
      </ConfirmDialog>
      <ConfirmDialog
        open={removingMany && chosen.length > 0}
        title={deleteManyTitle(chosen.length)}
        confirmLabel={m.delete}
        pending={removeMany.isPending}
        error={
          removeMany.isError ? (
            <FailureNotice error={removeMany.error} context="write" messages={backupDeleteMessages()} />
          ) : stillFailed.length > 0 ? (
            <Notice tone="error" title={deleteManyFailedTitle(stillFailed.length)}>
              <ul className={styles.failedList}>
                {stillFailed.map((file) => (
                  <li key={file.name}>{formatDateTime(file.created_at)}</li>
                ))}
              </ul>
            </Notice>
          ) : undefined
        }
        onConfirm={confirmRemoveMany}
        onCancel={() => setRemovingMany(false)}
      >
        <p>{m.deleteWarning}</p>
      </ConfirmDialog>
      <RestoreDialog file={restoring} onClose={() => setRestoring(null)} onRequested={(request) => {
        setRestoring(null);
        setWaitingFor(request);
      }} />
      {waitingFor === null ? null : <RestoreWaiting backupTime={waitingFor.backupTime} requestedAt={waitingFor.requestedAt} />}
    </div>
  );
}

/** 上传中的一行：文件名与细进度条、百分比、取消。收全后服务器校验文件时进度停在 100% 并写“正在校验”。 */
function UploadStrip({ state, onCancel }: { state: Exclude<BackupUploadState, { phase: "idle" }>; onCancel: () => void }) {
  const m = useMessages(systemMessages);
  const percent = state.total === 0 ? 100 : Math.floor((state.sent / state.total) * 100);
  return (
    <div className={styles.upload} data-settings-flush="">
      <div className={styles.uploadName}>
        <span className={styles.fileName} title={state.fileName}>{state.fileName}</span>
        <Meter thin label={m.uploadingFile(state.fileName)} value={state.sent} max={state.total} valueText={`${percent}%`} />
      </div>
      <span className={styles.percent} aria-hidden="true">{state.phase === "checking" ? m.checkingUpload : `${percent}%`}</span>
      <Button variant="icon" icon={<X size={16} />} label={m.cancelUpload} tooltip={m.cancelUpload} onClick={onCancel} />
    </div>
  );
}

/**
 * 页面刷新后报告本标签页发起的那次恢复：概览里的最近一次恢复与记下的请求时间相同才算，报告一次后忘掉。
 * 成功时“撤销”打开恢复前那份备份的确认框（它在列表里时）。
 */
function useRestoreResultToast(last: LastRestoreDTO | null | undefined, backups: readonly BackupFileDTO[], openRestore: (file: BackupFileDTO) => void) {
  const m = useMessages(systemMessages);
  const toast = useToast();
  const reported = useRef(false);
  useEffect(() => {
    if (last === undefined || reported.current) return;
    const request = pendingRestoreRequest();
    if (request === null) return;
    reported.current = true;
    forgetRestoreRequest();
    if (last === null || Date.parse(last.requested_at) !== Date.parse(request.requestedAt)) return;
    if (last.result === "restored") {
      const safety = last.safety_backup === null ? undefined : backups.find((file) => file.name === last.safety_backup);
      toast.show({
        tone: "success",
        message: m.restoredToast(request.backupTime),
        key: "backup-restore",
        action: safety === undefined ? undefined : <ToastButton onClick={() => openRestore(safety)}>{m.undo}</ToastButton>,
      });
      return;
    }
    toast.show({ tone: "error", message: last.result === "rolled_back" ? m.restoreRolledBack : m.restoreFailed, key: "backup-restore" });
  }, [last, backups, openRestore, toast, m]);
}

/** 全选：全部勾选时勾上，部分勾选时是半选状态；点它在“全部选中”与“全部取消”之间切换。labelHidden 时文字只给读屏（表头里）。 */
function SelectAll({ total, count, label, labelHidden = false, onChange }: { total: number; count: number; label: string; labelHidden?: boolean; onChange: (all: boolean) => void }) {
  const ref = useRef<HTMLInputElement>(null);
  const all = total > 0 && count === total;
  const some = count > 0 && !all;
  useEffect(() => {
    if (ref.current !== null) ref.current.indeterminate = some;
  }, [some]);
  return (
    <label className={styles.check}>
      <input ref={ref} type="checkbox" checked={all} onChange={() => onChange(!all)} />
      {labelHidden ? <VisuallyHidden>{label}</VisuallyHidden> : <span>{label}</span>}
    </label>
  );
}
