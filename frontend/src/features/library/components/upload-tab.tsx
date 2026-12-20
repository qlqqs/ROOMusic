import { Link, useNavigate } from "@tanstack/react-router";
import { Check, ChevronRight, Files, FileUp, Folder, FolderUp, Info, KeyRound, RotateCcw, TriangleAlert, Upload, X } from "lucide-react";
import { type ChangeEvent, type DragEvent, useEffect, useId, useRef, useState } from "react";
import { formatBytes } from "../../../shared/lib/bytes";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { formatDateTime } from "../../../shared/lib/time";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { Button, type Column, DataTable, FailureNotice, failureToast, Meter, Notice, Pagination, QueryContent, SettingRow, SettingsGroup, Skeleton, StatusTag, useToast, useTooltip } from "../../../shared/ui";
import type { RecentUploadDTO, UploadTargetDTO } from "../api/uploads";
import { useRecentUploads, useUploadTargets } from "../hooks/use-uploads";
import { pickedFromDataTransfer, pickedFromInput } from "../upload-files";
import { isSettled, type QueueGroup, type SkippedNotice } from "../upload-queue";
import { uploadQueue, useUploadQueue } from "../upload-store";
import styles from "./upload-tab.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

type GroupPhase = "selected" | "progress" | "failed" | "done" | "cancelled";

/** 一个文件夹的显示状态：失败优先，需要管理员重试。 */
export function groupPhase(group: QueueGroup, started: boolean): GroupPhase {
  if (!started) return "selected";
  if (group.cancelled) return "cancelled";
  if (group.files.some((file) => file.state === "failed")) return "failed";
  if (group.files.every((file) => isSettled(file.state))) return "done";
  return "progress";
}

/** 零散文件组没有文件夹名，直接放在所选目录顶层。 */
const groupLabel = (group: QueueGroup) => group.name ?? messagesFor(libraryMessages).looseFiles;
const groupKey = (group: QueueGroup) => group.name ?? "\u0000loose";
const trackCount = (group: QueueGroup) => group.files.filter((file) => file.audio).length;
const groupBytes = (group: QueueGroup) => group.files.reduce((sum, file) => sum + file.file.size, 0);
/** 组内显示的文件名：去掉开头的文件夹名。 */
const innerPath = (group: QueueGroup, path: string) => (group.name === null ? path : path.slice(group.name.length + 1));

/** 失败的操作（取消、重试）弹出错误提示，不打断其余文件夹。 */
function useCommand() {
  const toaster = useToast();
  return (command: Promise<void>, title: string) =>
    void command.catch((error: unknown) => {
      toaster.show(failureToast(error, { title }));
    });
}

/** 目标位置已有同名但内容不同的文件：不覆盖，逐个列在组下面。 */
function SkippedFiles({ group }: { group: QueueGroup }) {
  const m = useMessages(libraryMessages);
  const skipped = group.files.filter((file) => file.state === "skipped");
  if (skipped.length === 0) return null;
  return (
    <ul className={styles.skippedFiles} aria-label={m.skippedSameName(groupLabel(group))}>
      {skipped.map((file) => (
        <li key={file.path} className={styles.skippedFile}>
          <span className={styles.skippedName}>{innerPath(group, file.path)}</span>
          <span className={styles.meta}>{m.sameNameNotUploaded}</span>
        </li>
      ))}
    </ul>
  );
}

function GroupStatus({ group, phase }: { group: QueueGroup; phase: GroupPhase }) {
  const m = useMessages(libraryMessages);
  const total = groupBytes(group);
  const sent = group.files.reduce((sum, file) => sum + (isSettled(file.state) ? file.file.size : file.sent), 0);
  const failed = group.files.filter((file) => file.state === "failed").length;
  const skipped = group.files.filter((file) => file.state === "skipped").length;
  switch (phase) {
    case "selected":
      return null;
    case "cancelled":
      return <StatusTag tone="outline">{m.canceled}</StatusTag>;
    case "done":
      return skipped === 0 ? (
        <StatusTag tone="success" icon={<Check size={14} />}>
          {m.completed}
        </StatusTag>
      ) : (
        <StatusTag tone="outline">{m.skippedCount(skipped)}</StatusTag>
      );
    case "failed":
      return <StatusTag tone="accent">{m.failedCount(failed)}</StatusTag>;
    case "progress": {
      const percent = total === 0 ? 0 : Math.floor((sent / total) * 100);
      const done = group.files.filter((file) => isSettled(file.state)).length;
      return (
        <span className={styles.progress}>
          <span className={styles.bar}>
            <Meter label={m.uploadProgressOf(groupLabel(group))} value={total === 0 ? 0 : sent / total} max={1} />
          </span>
          <span className={styles.meta}>
            {percent}% · {formatCount(done)} / {formatCount(group.files.length)}
          </span>
        </span>
      );
    }
  }
}

function GroupAction({ group, phase }: { group: QueueGroup; phase: GroupPhase }) {
  const m = useMessages(libraryMessages);
  const run = useCommand();
  const label = groupLabel(group);
  const failedPaths = group.files.filter((file) => file.state === "failed").map((file) => file.path);
  switch (phase) {
    case "selected":
      return <Button variant="icon" icon={<X size={16} />} label={m.removeNamed(label)} onClick={() => uploadQueue.removeGroup(group.name)} />;
    case "progress":
      return <Button variant="icon" icon={<X size={16} />} label={m.cancelNamed(label)} tooltip={m.cancelGroup} onClick={() => run(uploadQueue.cancelGroup(group.name), m.cannotCancel)} />;
    case "failed":
      return <Button variant="icon" icon={<RotateCcw size={16} />} label={m.retryNamed(label)} tooltip={m.retryFailedFiles} onClick={() => run(Promise.all(failedPaths.map((path) => uploadQueue.retry(path))).then(() => undefined), m.cannotRetry)} />;
    case "done":
    case "cancelled":
      return <span />;
  }
}

function GroupRow({ group, started, locked }: { group: QueueGroup; started: boolean; locked: boolean }) {
  const m = useMessages(libraryMessages);
  const phase = groupPhase(group, started);
  const Icon = group.name === null ? Files : Folder;
  return (
    <li className={styles.item}>
      <div className={styles.row}>
        <Icon size={16} aria-hidden="true" className={styles.icon} />
        <span className={styles.name}>{groupLabel(group)}</span>
        <span className={styles.num}>{m.uploadTracks(trackCount(group))}</span>
        <span className={styles.num}>{formatBytes(groupBytes(group))}</span>
        <span className={styles.status}>
          <GroupStatus group={group} phase={phase} />
        </span>
        <span className={styles.action}>{locked ? <span /> : <GroupAction group={group} phase={phase} />}</span>
      </div>
      {started ? <SkippedFiles group={group} /> : null}
    </li>
  );
}

function SkippedNote({ skipped }: { skipped: readonly string[] }) {
  const m = useMessages(libraryMessages);
  const listed = skipped.slice(0, 20).join("\n") + (skipped.length > 20 ? `\n${m.moreFiles(skipped.length)}` : "");
  const tip = useTooltip(listed);
  return (
    <span className={styles.note} tabIndex={0} {...tip.triggerProps}>
      <Info size={14} aria-hidden="true" />
      {m.skippedUnsupported(skipped.length)}
      {tip.tooltip}
    </span>
  );
}

/** 上一批里已有同名文件、没有上传的：留到再选文件或关掉为止。 */
function LastSkipped({ notice, targets }: { notice: SkippedNotice; targets: readonly UploadTargetDTO[] }) {
  const m = useMessages(libraryMessages);
  const root = targets.find((target) => target.root_id === notice.rootId)?.name;
  const shown = notice.paths.slice(0, 20);
  return (
    <Notice tone="info" title={m.sameNameTitle(notice.paths.length)} action={<Button variant="icon" icon={<X size={16} />} label={m.close} onClick={() => uploadQueue.dismissNotice()} />}>
      <p className={styles.noticeLine}>{m.sameNameBody(root ?? null)}</p>
      <ul className={styles.noticeList}>
        {shown.map((path) => (
          <li key={path}>{path}</li>
        ))}
        {notice.paths.length > shown.length ? <li>{m.moreFiles(notice.paths.length)}</li> : null}
      </ul>
    </Notice>
  );
}

/** 拖放区与文件选择；有了清单之后收成一行，可以继续添加。 */
function DropZone({ compact }: { compact: boolean }) {
  const m = useMessages(libraryMessages);
  const fileInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  const hintId = useId();

  const choose = (event: ChangeEvent<HTMLInputElement>) => {
    const files = event.target.files;
    if (files !== null) uploadQueue.add(pickedFromInput(files));
    event.target.value = "";
  };
  const dragging = (event: DragEvent<HTMLDivElement>) => {
    if (!event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "copy";
    setOver(true);
  };
  const leave = (event: DragEvent<HTMLDivElement>) => {
    if (!(event.relatedTarget instanceof Node && event.currentTarget.contains(event.relatedTarget))) setOver(false);
  };
  const drop = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    setOver(false);
    void pickedFromDataTransfer(event.dataTransfer).then((picked) => uploadQueue.add(picked));
  };

  return (
    <div className={styles.drop} data-over={over || undefined} data-compact={compact || undefined} onDragEnter={dragging} onDragOver={dragging} onDragLeave={leave} onDrop={drop}>
      <span id={hintId} className={styles.dropHint}>
        <Upload size={16} aria-hidden="true" />
        {compact ? m.dropMore : m.dropFiles}
      </span>
      <span className={styles.pickers}>
        <input ref={fileInput} type="file" multiple className={styles.file} tabIndex={-1} aria-hidden="true" onChange={choose} />
        <input ref={folderInput} type="file" multiple {...{ webkitdirectory: "" }} className={styles.file} tabIndex={-1} aria-hidden="true" onChange={choose} />
        <Button variant="icon" icon={<FileUp size={16} />} label={m.chooseFiles} aria-describedby={hintId} onClick={() => fileInput.current?.click()} />
        <Button variant="icon" icon={<FolderUp size={16} />} label={m.chooseFolderUpload} aria-describedby={hintId} onClick={() => folderInput.current?.click()} />
      </span>
    </div>
  );
}

const startFailureMessages = {
  get insufficient_space() { return messagesFor(libraryMessages).insufficientSpace; },
  get upload_unwritable() { return messagesFor(libraryMessages).uploadUnwritable; },
  get root_disabled() { return messagesFor(libraryMessages).uploadRootDisabled; },
};

function UploadArea({ target }: { target: UploadTargetDTO }) {
  const m = useMessages(libraryMessages);
  const queue = useUploadQueue();
  const run = useCommand();
  // starting：建批次的请求还没返回，清单锁定、按钮显示提交中。
  const starting = queue.phase === "starting";
  const started = queue.phase === "uploading" || queue.phase === "finishing";
  const totalBytes = queue.groups.reduce((sum, group) => sum + groupBytes(group), 0);
  const totalTracks = queue.groups.reduce((sum, group) => sum + trackCount(group), 0);
  const available = target.available_bytes;
  // 服务端读不到剩余空间时给 0：只在拿到了空间时提前提示，空间不足最终由建批次的 507 判断。
  const tooBig = !started && available > 0 && totalBytes > available;

  return (
    <div className={styles.area}>
      {queue.phase === "selecting" ? <DropZone compact={queue.groups.length > 0} /> : null}
      {queue.groups.length === 0 ? null : (
        <ul className={styles.list} aria-label={m.uploadList}>
          {queue.groups.map((group) => (
            <GroupRow key={groupKey(group)} group={group} started={started} locked={starting} />
          ))}
        </ul>
      )}
      {queue.startError === null ? null : <FailureNotice title={m.uploadStartFailed} error={queue.startError} messages={startFailureMessages} />}
      {started ? (
        <div className={styles.foot}>
          <span className={styles.note}>{queue.phase === "finishing" ? m.writingAndScanning : m.warnBeforeClose}</span>
          {queue.phase === "finishing" ? null : (
            <Button icon={<X size={16} />} onClick={() => run(uploadQueue.cancelAll(), m.cannotCancel)}>
              {m.cancelAll}
            </Button>
          )}
        </div>
      ) : queue.groups.length === 0 && queue.skipped.length === 0 ? null : (
        <div className={styles.foot}>
          <span className={styles.notes}>
            {queue.skipped.length === 0 ? null : <SkippedNote skipped={queue.skipped} />}
            {tooBig ? (
              <span className={styles.note}>
                <TriangleAlert size={14} aria-hidden="true" />
                {m.notEnoughSpace(formatBytes(available))}
              </span>
            ) : null}
          </span>
          <span className={styles.buttons}>
            <Button disabled={starting} onClick={() => uploadQueue.clear()}>{m.clear}</Button>
            <Button variant="primary" icon={<Upload size={16} />} busy={starting} disabled={queue.groups.length === 0 || tooBig} onClick={() => void uploadQueue.start()}>
              {m.uploadSummary(totalTracks, formatBytes(totalBytes))}
            </Button>
          </span>
        </div>
      )}
    </div>
  );
}

const LAST_ROOT_KEY = "roomusic.upload.root";

function rememberedRoot(): string | null {
  try {
    return window.localStorage.getItem(LAST_ROOT_KEY);
  } catch {
    return null;
  }
}

function rememberRoot(rootId: string) {
  try {
    window.localStorage.setItem(LAST_ROOT_KEY, rootId);
  } catch {
    // 存不了只是下次不记得，不影响上传。
  }
}

/** 选择阶段的目标目录：沿用队列里已选的；无效时取上次用过的，再退到第一个可写的。上传中沿用已选的。 */
function useTargetChoice(targets: readonly UploadTargetDTO[]) {
  const queue = useUploadQueue();
  const current = targets.find((target) => target.root_id === queue.rootId);
  const usable = current !== undefined && (current.writable || queue.phase !== "selecting");
  useEffect(() => {
    if (usable || queue.phase !== "selecting") return;
    const writable = targets.filter((target) => target.writable);
    const remembered = rememberedRoot();
    const next = writable.find((target) => target.root_id === remembered) ?? writable[0];
    if (next !== undefined) uploadQueue.setRoot(next.root_id);
  }, [usable, queue.phase, targets]);
  return usable ? current : undefined;
}

function TargetPicker({ targets, selected, locked }: { targets: readonly UploadTargetDTO[]; selected: UploadTargetDTO | undefined; locked: boolean }) {
  const m = useMessages(libraryMessages);
  const description = selected === undefined ? undefined : m.freeSpace(selected.path, selected.available_bytes > 0 ? formatBytes(selected.available_bytes) : null);
  return (
    <SettingRow label={m.uploadTo} description={description}>
      {(ids) => (
        <select
          id={ids.controlId}
          aria-describedby={ids.descriptionId}
         
          value={selected?.root_id ?? ""}
          disabled={locked}
          onChange={(event) => {
            uploadQueue.setRoot(event.target.value);
            rememberRoot(event.target.value);
          }}
        >
          {selected === undefined ? <option value="">{m.noWritableRoot}</option> : null}
          {targets.map((target) => (
            <option key={target.root_id} value={target.root_id} disabled={!target.writable}>
              {target.writable ? target.name : m.readOnly(target.name)}
            </option>
          ))}
        </select>
      )}
    </SettingRow>
  );
}

function UploadTargets({ targets }: { targets: readonly UploadTargetDTO[] }) {
  const m = useMessages(libraryMessages);
  const queue = useUploadQueue();
  const selected = useTargetChoice(targets);
  if (targets.length === 0)
    return (
      <Notice tone="warning" title={m.noUploadRoot} action={<Link to="/settings/library">{m.goAddFolder}</Link>}>
        {m.noUploadRootBody}
      </Notice>
    );
  return (
    <>
      <TargetPicker targets={targets} selected={selected} locked={queue.phase !== "selecting"} />
      {queue.notice === null ? null : <LastSkipped notice={queue.notice} targets={targets} />}
      {selected === undefined ? (
        <Notice tone="warning" title={m.allReadOnly}>
          {m.allReadOnlyBody}
        </Notice>
      ) : (
        <UploadArea target={selected} />
      )}
    </>
  );
}

function RecentResult({ item }: { item: RecentUploadDTO }) {
  const m = useMessages(libraryMessages);
  if (item.status === "uploading") return <StatusTag>{m.uploading}</StatusTag>;
  if (item.status === "cancelled") return <StatusTag tone="outline">{m.canceled}</StatusTag>;
  if (item.status === "interrupted") return <StatusTag tone="outline">{m.interrupted}</StatusTag>;
  if (item.failed_count > 0) return <StatusTag tone="accent">{m.failedCount(item.failed_count)}</StatusTag>;
  if (item.scan_status === "running") return <StatusTag>{m.scanningShort}</StatusTag>;
  if (item.skipped_count > 0) return <StatusTag tone="outline">{m.skippedCount(item.skipped_count)}</StatusTag>;
  if (item.scan_status === null || item.scan_status === "succeeded")
    return (
      <StatusTag tone="success" icon={<Check size={14} />}>
        {m.imported}
      </StatusTag>
    );
  return <StatusTag tone="outline">{m.scanIncomplete}</StatusTag>;
}

/** 上传时间；用访问令牌上传的批次后面跟一个钥匙图标，令牌名称在悬停提示与读屏名里。 */
function RecentTime({ item }: { item: RecentUploadDTO }) {
  const m = useMessages(libraryMessages);
  const label = item.token_name === null ? undefined : m.uploadedWithToken(item.token_name);
  const tip = useTooltip(label);
  return (
    <span className={styles.recentTime}>
      {formatDateTime(item.created_at)}
      {label === undefined ? null : (
        <>
          <span className={styles.tokenMark} role="img" aria-label={label} {...tip.triggerProps}>
            <KeyRound size={14} aria-hidden="true" />
          </span>
          {tip.tooltip}
        </>
      )}
    </span>
  );
}

/** 文件夹名，零散文件写成“N 个零散文件”。 */
function recentContent(item: RecentUploadDTO): string {
  const m = messagesFor(libraryMessages);
  const parts = [...item.folder_names];
  if (item.loose_count > 0) parts.push(m.looseCount(item.loose_count));
  return parts.join(m.listJoin);
}

const recentColumns: Column<RecentUploadDTO>[] = [
  { id: "time", get header() { return messagesFor(libraryMessages).time; }, rowHeader: true, width: "22%", cell: (item) => <RecentTime item={item} /> },
  { id: "root", get header() { return messagesFor(libraryMessages).folders; }, truncate: true, width: "14%", cell: (item) => item.root_name ?? messagesFor(libraryMessages).removedRoot },
  { id: "folders", get header() { return messagesFor(libraryMessages).content; }, truncate: true, width: "30%", cellTitle: recentContent, cell: recentContent },
  { id: "tracks", get header() { return messagesFor(libraryMessages).tracks; }, numeric: true, cell: (item) => messagesFor(libraryMessages).uploadTracks(item.track_count) },
  { id: "result", get header() { return messagesFor(libraryMessages).result; }, cell: (item) => <RecentResult item={item} /> },
  {
    id: "scan",
    get header() { return messagesFor(libraryMessages).scan; },
    hideLabelWhenStacked: true,
    cell: (item) =>
      item.scan_id === null ? null : (
        <Link to="/settings/library/scans/$scanId" params={{ scanId: item.scan_id }} className={styles.detailLink} aria-label={messagesFor(libraryMessages).viewScanOf(formatDateTime(item.created_at))}>
          <ChevronRight size={16} aria-hidden="true" />
        </Link>
      ),
  },
];

function RecentUploads({ page }: { page: number }) {
  const m = useMessages(libraryMessages);
  const recent = useRecentUploads(page);
  const navigate = useNavigate();
  const pagination = recent.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !recent.isPlaceholderData,
    onOutOfRange: (lastPage) => void navigate({ to: "/settings/library", search: (previous) => ({ ...previous, tab: "upload", upload_page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });
  const data = recent.data;
  const paged = data !== undefined && !outOfRange && data.pagination.total > data.pagination.page_size;
  return (
    <SettingsGroup
      title={m.recentUploads}
      footer={
        paged ? (
          <Pagination
            label={m.recentUploadsPagination}
            align="end"
            page={data.pagination.page}
            pageCount={pageCountOf(data.pagination.total, data.pagination.page_size)}
            renderLink={(target, props) => <Link activeOptions={{ exact: true }} to="/settings/library" search={(previous) => ({ ...previous, tab: "upload", upload_page: target > 1 ? target : undefined })} {...props} />}
          />
        ) : null
      }
    >
      <QueryContent query={recent} loading={<Skeleton label={m.loadingRecentUploads} lines={2} />}>
        {(result) =>
          outOfRange ? (
            <Skeleton label={m.loadingRecentUploads} lines={2} />
          ) : result.pagination.total === 0 ? (
            <p className={styles.empty}>{m.noUploads}</p>
          ) : (
            <div aria-busy={recent.isPlaceholderData}>
              <DataTable caption={m.recentUploads} columns={recentColumns} rows={result.items} rowKey={(item) => item.id} />
            </div>
          )
        }
      </QueryContent>
    </SettingsGroup>
  );
}

/**
 * 曲库的“上传”标签页（管理员）：先选上传到哪个音乐目录，再拖入或选择文件与文件夹；文件按原有结构放进所选目录，
 * 同名的已有文件不覆盖；传完由服务端写入并扫描。没有可用目录或都只读时，拖放区换成说明。下方是最近上传，页码在地址里（upload_page）。
 */
export function UploadTab({ page }: { page: number }) {
  const m = useMessages(libraryMessages);
  const targets = useUploadTargets();
  return (
    <>
      <SettingsGroup>
        <QueryContent query={targets} loading={<Skeleton label={m.checkingRoots} lines={2} />}>
          {(items) => <UploadTargets targets={items} />}
        </QueryContent>
      </SettingsGroup>
      <RecentUploads page={page} />
    </>
  );
}
