import { Link } from "@tanstack/react-router";
import { ArrowRight, Check, Disc3, FileText, FileX, Hourglass, ImageIcon, Lock } from "lucide-react";
import { useId, type ReactNode } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog, Notice, Skeleton, Spinner } from "../../../shared/ui";
import { artworkPath } from "../../catalog";
import type { TagChangeDTO, TagFileDTO, TagReleasePreviewDTO, TagRunDTO } from "../api/decoders";
import { useTagReleasePreview } from "../hooks/use-tag-writeback";
import { fieldName, fieldNames, skipReason, skipReasons, tagWritebackMessages } from "../messages";
import { useMessages } from "../../../shared/i18n";
import { cx } from "../../../shared/lib/class-names";
import { startFailureMessages, waitingText } from "./run-text";
import styles from "./write-release-dialog.module.css";

export type WriteRelease = { id: string; title: string; artworkId: string | null };

type WriteReleaseDialogProps = {
  open: boolean;
  release: WriteRelease;
  /** 这次对话框发起、还在跑的写入；没有时为 null。 */
  run: TagRunDTO | null;
  starting: boolean;
  startError: unknown;
  onWrite: () => void;
  onClose: () => void;
};

/**
 * 写入一张专辑的文件标签：打开时读这张专辑的文件，列出要改的标签——整张专辑共同的、各首单曲的、保持原样的（待核实、旁边已有歌词文件、写不了的文件）。
 * 已一致、目录没有允许写入、目录只读、CUE 分轨时只写一句现状。写入在后台进行，进行中按钮显示“正在写入…”，等扫描时上方写原因；
 * 关掉对话框不影响写入，结果在顶部弹出提示。
 */
export function WriteReleaseDialog({ open, release, run, starting, startError, onWrite, onClose }: WriteReleaseDialogProps) {
  const m = useMessages(tagWritebackMessages);
  const titleId = useId();
  const preview = useTagReleasePreview(release.id, open);
  // 每次打开都重新读文件：读到之前不显示上一次的结果，也不能确认。
  const data = preview.isFetching ? undefined : preview.data;
  const busy = starting || run !== null;
  const changed = data?.summary.changed_files ?? 0;
  const actionable = data === undefined || data.status === "changes";
  return (
    <ModalDialog open={open} titleId={titleId} onRequestClose={onClose} size="lg">
      <DialogHeader titleId={titleId} title={m.writeTags} description={data === undefined ? release.title : `${release.title} · ${m.fileCount(data.summary.files)}`} onClose={onClose} />
      <DialogBody>
        {run?.waiting == null ? null : <Notice tone="info">{waitingText(run.waiting)}</Notice>}
        {startError == null ? null : <FailureNotice error={startError} context="write" title={m.startFailed} messages={startFailureMessages()} />}
        {preview.isError ? <FailureNotice error={preview.error} context="read" title={m.previewFailed} /> : null}
        {data === undefined ? preview.isError ? null : <Skeleton label={m.writeTags} lines={5} /> : <PreviewBody preview={data} artworkId={release.artworkId} />}
      </DialogBody>
      <DialogFooter>
        <Button variant="secondary" onClick={onClose}>
          {actionable ? m.cancel : m.close}
        </Button>
        {actionable ? (
          <Button variant="primary" busy={busy} disabled={data === undefined || changed === 0} icon={busy ? <Spinner /> : undefined} onClick={onWrite}>
            {busy ? m.writing : m.writeFiles(changed)}
          </Button>
        ) : null}
      </DialogFooter>
    </ModalDialog>
  );
}

function PreviewBody({ preview, artworkId }: { preview: TagReleasePreviewDTO; artworkId: string | null }) {
  const m = useMessages(tagWritebackMessages);
  const root = preview.files[0]?.root_name ?? "";
  switch (preview.status) {
    case "changes":
      return <Changes files={preview.files} artworkId={artworkId} />;
    case "unchanged":
      return <State icon={<Check size={28} strokeWidth={1.5} />}>{m.stateUnchanged}</State>;
    case "root_not_authorized":
      return (
        <State icon={<Lock size={28} strokeWidth={1.5} />} action={<Link to="/settings/library">{m.goSettings}</Link>}>
          {m.stateNotAuthorized(root)}
        </State>
      );
    case "root_unwritable":
      return <State icon={<Lock size={28} strokeWidth={1.5} />}>{m.stateUnwritable(root)}</State>;
    case "cue_release":
      return <State icon={<Disc3 size={28} strokeWidth={1.5} />}>{m.stateCue}</State>;
    default:
      return (
        <>
          <State icon={<FileX size={28} strokeWidth={1.5} />}>{m.stateSkipped}</State>
          <Kept files={preview.files} />
        </>
      );
  }
}

function State({ icon, action, children }: { icon: ReactNode; action?: ReactNode; children: ReactNode }) {
  return (
    <div className={styles.state}>
      <span className={styles.stateIcon} aria-hidden="true">
        {icon}
      </span>
      <b>{children}</b>
      {action}
    </div>
  );
}

/** 整张专辑：各文件共同的改动按标签合并；改前的值各文件不同时写“各文件不同”。 */
type AlbumRow = { field: string; before: readonly string[] | null; after: readonly string[] };

function albumRows(files: readonly TagFileDTO[]): AlbumRow[] {
  const rows = new Map<string, AlbumRow>();
  for (const file of files) {
    for (const change of file.album_changes) {
      const row = rows.get(change.field);
      if (row === undefined) rows.set(change.field, { field: change.field, before: change.before, after: change.after });
      else if (row.before !== null && !sameValues(row.before, change.before)) row.before = null;
    }
  }
  return [...rows.values()];
}

function sameValues(left: readonly string[], right: readonly string[]): boolean {
  return left.length === right.length && left.every((value, index) => value === right[index]);
}

function Changes({ files, artworkId }: { files: readonly TagFileDTO[]; artworkId: string | null }) {
  const m = useMessages(tagWritebackMessages);
  const names = useMessages(fieldNames);
  const album = albumRows(files);
  const multiDisc = new Set(files.map((file) => file.disc_number)).size > 1;
  const tracks = files.filter((file) => file.track_changes.length > 0).sort((a, b) => a.disc_number - b.disc_number || a.track_number - b.track_number);
  return (
    <>
      {album.length === 0 ? null : (
        <section className={styles.block}>
          <h3 className={styles.blockTitle}>{m.albumBlock}</h3>
          <div className={styles.albumGrid}>
            {album.map((row) => (
              <ChangeCells key={row.field} label={fieldName(names, row.field)} change={row} artworkId={artworkId} />
            ))}
          </div>
        </section>
      )}
      {tracks.length === 0 ? null : (
        <section className={styles.block}>
          <h3 className={styles.blockTitle}>{m.trackBlock}</h3>
          <div className={styles.trackGrid}>
            {tracks.flatMap((file) =>
              file.track_changes.map((change, index) => (
                <ChangeCells
                  key={`${file.track_id}:${change.field}`}
                  number={index === 0 ? trackNumber(file, multiDisc) : ""}
                  continued={index > 0}
                  label={fieldName(names, change.field)}
                  change={change}
                  artworkId={null}
                />
              )),
            )}
          </div>
        </section>
      )}
      <Kept files={files} />
    </>
  );
}

function trackNumber(file: TagFileDTO, multiDisc: boolean): string {
  const track = String(file.track_number).padStart(2, "0");
  return multiDisc ? `${file.disc_number}-${track}` : track;
}

/**
 * 一行改动：（曲号）标签名、改前、箭头、改后。值有多个时用分号连起来；没有值写“—”。
 * 封面：整张专辑的新封面显示专辑封面缩略图；单曲自己的封面没有图片地址，写“曲目封面”（artworkId 为 null）；改后为空表示删除，写“—”。
 */
function ChangeCells({ number, continued = false, label, change, artworkId }: { number?: string; continued?: boolean; label: string; change: AlbumRow | TagChangeDTO; artworkId: string | null }) {
  const m = useMessages(tagWritebackMessages);
  const cont = continued ? styles.continued : undefined;
  const cover = change.field === "ARTWORK";
  return (
    <>
      {number === undefined ? null : <span className={cx(styles.number, cont)}>{number}</span>}
      <span className={cx(styles.field, cont)}>{label}</span>
      <span className={cx(styles.before, cont)}>
        {change.before === null ? <span className={styles.muted}>{m.variesByFile}</span> : cover ? <OldCover present={change.before.length > 0} /> : <Value values={change.before} />}
      </span>
      <span className={cx(styles.arrow, cont)} aria-hidden="true">
        <ArrowRight size={14} />
      </span>
      <span className={cx(styles.after, cont)}>{cover ? <NewCover present={change.after.length > 0} artworkId={artworkId} /> : <Value values={change.after} />}</span>
    </>
  );
}

function Value({ values }: { values: readonly string[] }) {
  if (values.length === 0) return <span className={styles.muted}>—</span>;
  const text = values.join("; ");
  return (
    <span className={styles.value} title={text}>
      {text}
    </span>
  );
}

/** 文件里原来的封面：只有摘要，没有图片地址，用一个封面形状的占位表示“有”。 */
function OldCover({ present }: { present: boolean }) {
  const m = useMessages(tagWritebackMessages);
  if (!present) return <span className={styles.muted}>—</span>;
  return (
    <span className={styles.thumbPlaceholder} role="img" aria-label={m.fileCover}>
      <ImageIcon size={14} aria-hidden="true" />
    </span>
  );
}

function NewCover({ present, artworkId }: { present: boolean; artworkId: string | null }) {
  const m = useMessages(tagWritebackMessages);
  if (!present) return <span className={styles.muted}>—</span>;
  if (artworkId === null) return <span>{m.trackCover}</span>;
  return <img className={styles.thumb} src={artworkPath(artworkId, 128)} alt={m.newCover} />;
}

/** 保持原样：待核实的标签、旁边已有歌词文件的曲目、写不了的文件（按原因计数）。 */
function Kept({ files }: { files: readonly TagFileDTO[] }) {
  const m = useMessages(tagWritebackMessages);
  const names = useMessages(fieldNames);
  const reasons = useMessages(skipReasons);
  // 同一个标签在有的文件里整键待核实、有的只是部分值待核实时，按整键说。
  const unverified = new Map<string, "unverified" | "unverified_partial">();
  for (const kept of files.flatMap((file) => file.kept)) {
    if (kept.reason === "sidecar_lyrics") continue;
    if (unverified.get(kept.field) !== "unverified") unverified.set(kept.field, kept.reason);
  }
  const lyrics = files.filter((file) => file.kept.some((kept) => kept.reason === "sidecar_lyrics")).length;
  const skipped = new Map<string, number>();
  for (const file of files) if (file.reason !== undefined) skipped.set(file.reason, (skipped.get(file.reason) ?? 0) + 1);
  if (unverified.size === 0 && lyrics === 0 && skipped.size === 0) return null;
  return (
    <section className={styles.block}>
      <h3 className={styles.blockTitle}>{m.keptBlock}</h3>
      <ul className={styles.kept}>
        {[...unverified].map(([field, reason]) => (
          <li key={field}>
            <Hourglass size={14} aria-hidden="true" />
            <span>{fieldName(names, field)}</span>
            <span className={styles.why}>{reason === "unverified" ? m.keptUnverified : m.keptUnverifiedPartial}</span>
          </li>
        ))}
        {lyrics === 0 ? null : (
          <li>
            <FileText size={14} aria-hidden="true" />
            <span>{fieldName(names, "LYRICS")}</span>
            <span className={styles.why}>{m.keptLyrics(lyrics)}</span>
          </li>
        )}
        {[...skipped].map(([reason, count]) => (
          <li key={reason}>
            <FileX size={14} aria-hidden="true" />
            <span>{m.fileCount(count)}</span>
            <span className={styles.why}>{skipReason(reasons, reason)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
