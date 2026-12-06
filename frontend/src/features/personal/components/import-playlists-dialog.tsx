import { Link } from "@tanstack/react-router";
import { Check, ChevronDown, CircleDashed, CircleSlash, FileAudio, Globe, RotateCcw, TriangleAlert } from "lucide-react";
import { useId, useRef, useState } from "react";
import { describeError, failureOf, isHttpFailure } from "../../../shared/api";
import { Button, DialogBody, DialogFooter, DialogHeader, Meter, ModalDialog, RequestIdButton, Spinner } from "../../../shared/ui";
import { punct, useMessages } from "../../../shared/i18n";
import type { PlaylistImportedDTO } from "../api/decoders";
import type { ImportJob } from "../hooks/use-import-playlists";
import { personalMessages } from "../messages";
import { playlistFailureMessages } from "../playlist-text";
import styles from "./import-playlists-dialog.module.css";

type ImportPlaylistsDialogProps = {
  jobs: readonly ImportJob[];
  busy: boolean;
  /** 正有文件拖到对话框上：列表描一圈虚线，放下就排到后面。 */
  dropping: boolean;
  onRetry: (job: ImportJob) => void;
  onClose: () => void;
};

/** 文件里的条目总数（不含同一首的重复）：收入的、超出上限的与没对上的。 */
const entryTotal = ({ stats }: PlaylistImportedDTO) => stats.imported + stats.over_limit + stats.unmatched_total;

const WEB_ADDRESS = /^[a-z][a-z0-9+.-]*:\/\//i;

/** 没对上的一行：文件路径拆成文件名与所在目录（目录一行放不下时省略末尾），网络地址整串显示并说明不能导入。 */
function UnmatchedLine({ line, text }: { line: number; text: string }) {
  const m = useMessages(personalMessages);
  const web = WEB_ADDRESS.test(text) && !/^file:/i.test(text);
  const cut = Math.max(text.lastIndexOf("/"), text.lastIndexOf("\\"));
  const [name, dir] = web || cut < 0 ? [text, ""] : [text.slice(cut + 1), text.slice(0, cut + 1)];
  const Icon = web ? Globe : FileAudio;
  return (
    <li className={styles.line} title={text}>
      <Icon className={styles.lineIcon} size={14} aria-hidden="true" />
      <span className={styles.lineMain}>
        <span className={web ? styles.lineUrl : styles.lineName}>{name}</span>
        {web ? <span className={styles.lineDir}>{m.importWebAddress}</span> : dir === "" ? null : <span className={styles.lineDir}>{dir}</span>}
      </span>
      <span className={styles.lineNo}>{m.lineNumber(line)}</span>
    </li>
  );
}

function Swatch({ pattern }: { pattern: "stripe" | "muted" }) {
  return <span className={styles.swatch} data-pattern={pattern} aria-hidden="true" />;
}

/** 建好的歌单：名字（链接）、右侧“收入 / 条目”，下面一条分段计量条（实心按路径、斜纹按歌名、灰色超出上限，空着的是没对上的），再下面是来源文件与说明。 */
function JobResult({ job, onOpen }: { job: Extract<ImportJob, { status: "done" }>; onOpen: () => void }) {
  const m = useMessages(personalMessages);
  const listId = useId();
  const [open, setOpen] = useState(false);
  const { playlist, stats, unmatched } = job.result;
  const total = entryTotal(job.result);
  return (
    <>
      <Link to="/me/playlists/$playlistId" params={{ playlistId: playlist.id }} className={styles.playlist} onClick={onOpen}>
        {playlist.name}
      </Link>
      <span className={styles.figure} aria-hidden="true">
        {stats.imported}
        <span className={styles.of}> / {total}</span>
      </span>
      <div className={styles.span}>
        <Meter
          thin
          label={m.importMeter(playlist.name)}
          valueText={m.importMeterValue(stats.imported, total)}
          max={total}
          parts={[
            { key: "path", value: stats.by_path },
            { key: "name", value: stats.by_name, pattern: "stripe" },
            { key: "over", value: stats.over_limit, pattern: "muted" },
          ]}
        />
      </div>
      <div className={styles.meta}>
        <span className={styles.notes}>
          <span className={styles.source}>{job.file.name}</span>
          {stats.by_name > 0 ? (
            <span className={styles.note}>
              <Swatch pattern="stripe" />
              {m.importByName(stats.by_name)}
            </span>
          ) : null}
          {stats.over_limit > 0 ? (
            <span className={styles.note}>
              <Swatch pattern="muted" />
              {m.importOverLimit(stats.over_limit)}
            </span>
          ) : null}
          {stats.duplicates > 0 ? <span className={styles.note}>{m.importDuplicates(stats.duplicates)}</span> : null}
        </span>
        {stats.unmatched_total === 0 ? null : (
          <button type="button" className={styles.toggle} aria-expanded={open} aria-controls={listId} onClick={() => setOpen((value) => !value)}>
            {m.importNotFound(stats.unmatched_total)}
            <ChevronDown className={styles.chevron} size={14} aria-hidden="true" />
          </button>
        )}
      </div>
      {stats.unmatched_total === 0 ? null : (
        <div id={listId} className={styles.linesBox} hidden={!open}>
          <ul className={styles.lines} aria-label={m.importNotFoundList}>
            {unmatched.map((entry) => (
              <UnmatchedLine key={entry.line} line={entry.line} text={entry.text} />
            ))}
          </ul>
          {unmatched.length < stats.unmatched_total ? <p className={styles.firstOf}>{m.importFirstOf(unmatched.length, stats.unmatched_total)}</p> : null}
        </div>
      )}
    </>
  );
}

/** 没有建成歌单：整份都没对上时是中性的说明；其余是错误（警示色），结果不确定时右侧给“重试”（同一个键）。 */
function JobFailure({ job, onRetry }: { job: Extract<ImportJob, { status: "failed" }>; onRetry: () => void }) {
  const m = useMessages(personalMessages);
  const failure = failureOf(job.error);
  const empty = isHttpFailure(failure, 422, "playlist_import_empty");
  const { message, requestId } = describeError(job.error, {
    context: "write",
    messages: { ...playlistFailureMessages(), playlist_file_too_large: m.importFileTooLarge },
  });
  return (
    <>
      <span className={styles.file}>{job.file.name}</span>
      <span className={styles.figure}>{job.uncertain ? <Button variant="icon" icon={<RotateCcw size={16} />} label={m.retry} onClick={onRetry} /> : null}</span>
      <p className={empty ? styles.quiet : styles.error}>
        {empty ? m.importEmpty : message}
        {empty || requestId === null ? null : <RequestIdButton requestId={requestId} />}
      </p>
    </>
  );
}

function JobGlyph({ job }: { job: ImportJob }) {
  const m = useMessages(personalMessages);
  switch (job.status) {
    case "waiting":
      return <CircleDashed className={styles.waiting} size={16} role="img" aria-label={m.importWaiting} />;
    case "pending":
      return <Spinner label={m.importing} />;
    case "done":
      return <Check className={styles.ok} size={16} role="img" aria-label={m.imported} />;
    case "failed":
      return isHttpFailure(failureOf(job.error), 422, "playlist_import_empty") ? (
        <CircleSlash className={styles.waiting} size={16} aria-hidden="true" />
      ) : (
        <TriangleAlert className={styles.alert} size={16} aria-hidden="true" />
      );
  }
}

/** 底部的进度与汇总：进行中说到第几个，结束后说建了几个歌单、共几首，有没导入的文件另说。 */
function Summary({ jobs, busy }: { jobs: readonly ImportJob[]; busy: boolean }) {
  const m = useMessages(personalMessages);
  const done = jobs.filter((job) => job.status === "done");
  const failed = jobs.length - done.length - jobs.filter((job) => job.status === "waiting" || job.status === "pending").length;
  const text = busy
    ? m.importProgress(done.length + failed + 1, jobs.length)
    : [done.length > 0 ? m.importSummary(done.length, done.reduce((sum, job) => sum + job.result.stats.imported, 0)) : null, failed > 0 ? m.importFailedFiles(failed) : null]
        .filter((part) => part !== null)
        .join(punct().clause);
  return (
    <span role="status" className={styles.summary}>
      {text}
    </span>
  );
}

/**
 * 导入歌单的进度与结果：每个文件一行，按选择的顺序逐个导入。左列是状态，中间是歌单名（未建成时是文件名），右列是“收入 / 条目”；
 * 计量条一眼看出对上了多少，没对上的条目按右下角的数目展开。导入进行中不能关闭（关掉也停不下已发出的请求，结果会看不到）。
 */
export function ImportPlaylistsDialog({ jobs, busy, dropping, onRetry, onClose }: ImportPlaylistsDialogProps) {
  const m = useMessages(personalMessages);
  const titleId = useId();
  // 导入中关闭与“完成”都不可用，没有可聚焦的按钮：打开时把焦点放在列表上，而不是让整个对话框带着焦点框。
  const listRef = useRef<HTMLUListElement>(null);
  const close = () => {
    if (!busy) onClose();
  };
  return (
    <ModalDialog open={jobs.length > 0} titleId={titleId} size="lg" onRequestClose={close} initialFocus={listRef}>
      <DialogHeader titleId={titleId} title={m.importPlaylists} onClose={close} closeDisabled={busy} />
      <DialogBody>
        <ul ref={listRef} tabIndex={-1} className={styles.jobs} aria-busy={busy} data-dropping={dropping || undefined}>
          {jobs.map((job) => (
            <li key={job.id} className={styles.job} data-status={job.status}>
              <span className={styles.glyph}>
                <JobGlyph job={job} />
              </span>
              {job.status === "done" ? (
                <JobResult job={job} onOpen={onClose} />
              ) : job.status === "failed" ? (
                <JobFailure job={job} onRetry={() => onRetry(job)} />
              ) : (
                <>
                  <span className={styles.file}>{job.file.name}</span>
                  <span className={styles.figure} />
                  {job.status === "pending" ? <p className={styles.quiet}>{m.importMatching}</p> : null}
                </>
              )}
            </li>
          ))}
        </ul>
      </DialogBody>
      <DialogFooter divided status={<Summary jobs={jobs} busy={busy} />}>
        <Button variant="primary" onClick={close} disabled={busy}>
          {m.done}
        </Button>
      </DialogFooter>
    </ModalDialog>
  );
}
