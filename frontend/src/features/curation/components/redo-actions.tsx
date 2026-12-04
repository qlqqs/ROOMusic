import { type ReactNode, useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { ConfirmDialog, FailureNotice, LoadFailure, Notice, type ProcessOption, useMutationToast, VisuallyHidden } from "../../../shared/ui";
import type { CurationProgressDTO, RedoPreviewDTO } from "../api/decoders";
import { useRedoCorrections, useRedoJudgements, useRedoPreview, useRequeryAll } from "../hooks/use-redo";
import styles from "./redo.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 全库重做接口的错误码说明（其余按通用说法）。 */
export const redoFailureMessages = {
  get redo_running() { return messagesFor(curationMessages).redoRunningFailure; },
  get scan_running() { return messagesFor(curationMessages).scanRunningFailure; },
  get model_unavailable() { return messagesFor(curationMessages).modelUnavailableFailure; },
} as const;

/** 确认框的主句：涉及的数量放大写在前面，单位与要做的事接在后面。 */
export function Lead({ count, unit, children }: { count: number; unit: string; children: ReactNode }) {
  return (
    <p className={styles.lead}>
      <span className={styles.figure}>
        <strong>{formatCount(count)}</strong> {unit}
      </span>
      <span>{children}</span>
    </p>
  );
}

/** 警示：写明后果，排在确认框正文最后；用行内提示的警示档，不另写警示色。 */
export function Caution({ children }: { children: ReactNode }) {
  return <Notice tone="warning">{children}</Notice>;
}

/** 全库重扫进行中时，各行单独的全部重做停用（Q4）。 */
export function redoLock(progress: CurationProgressDTO): string | null {
  const m = messagesFor(curationMessages);
  return progress.redo_run?.state === "running" ? m.redoLocked : null;
}

/** 模型环节能不能用（R7）：没配模型或模型层暂停时，模型的全部重做停用；到每日上限或临时退避只是排队等。 */
export function modelBlock(model: CurationProgressDTO["model"]): string | null {
  const m = messagesFor(curationMessages);
  if (!model.configured) return m.modelNotConfigured;
  if (model.pause_kind === "configuration" || model.pause_kind === "empty_replies") return m.modelLayerPaused;
  if (model.state === "paused" && model.pause_kind !== "daily_limit" && model.pause_kind !== "temporary") return m.modelLayerPaused;
  return null;
}

/** 数量还在读或读不到时，确认框里写一句，确认按钮停用。 */
function PreviewState({ preview }: { preview: ReturnType<typeof useRedoPreview> }) {
  const m = useMessages(curationMessages);
  if (preview.isError) return <LoadFailure error={preview.error} context="read" onRetry={preview.refetch} title={m.countFailed} />;
  return <p className={styles.quiet}>{m.counting}</p>;
}

/** 一个全部重做：做法下拉里的一项（选中后“开始”打开确认框）、行内的确认框、行下方的结果提示，由所在的行分别摆放。 */
export type RedoAction = { option: ProcessOption; open: () => void; dialog: ReactNode; reset: () => void };

/** 模型修正一行的「全部重新修正」：所有目录交给模型重做（R3）。 */
export function useRedoCorrectionsAction(block: string | null, resetRetry: () => void): RedoAction {
  const m = useMessages(curationMessages);
  const [open, setOpen] = useState(false);
  const preview = useRedoPreview(open);
  const redo = useRedoCorrections();
  // 结果弹在顶部；失败留在确认对话框里。
  useMutationToast(redo, { key: "correction-row", success: (result) => m.correctionsQueued(result.data.count), failure: false });
  const data = preview.data;
  return {
    option: { value: "all", label: m.redoCorrections, tooltip: block ?? m.redoCorrectionsTip, disabled: block !== null },
    open: () => { redo.reset(); setOpen(true); },
    dialog: (
      <ConfirmDialog
        open={open}
        title={m.redoCorrectionsQuestion}
        confirmLabel={m.redoCorrections}
        pending={redo.isPending}
        confirmDisabled={data === undefined || data.corrections.scopes === 0}
        error={redo.isError ? <FailureNotice error={redo.error} context="write" messages={redoFailureMessages} /> : undefined}
        onCancel={() => setOpen(false)}
        onConfirm={() => {
          resetRetry();
          redo.mutate(undefined, { onSuccess: () => setOpen(false) });
        }}
      >
        {data === undefined ? (
          <PreviewState preview={preview} />
        ) : (
          <>
            <Lead count={data.corrections.scopes} unit={m.foldersUnit}>{m.redoCorrectionsLead}</Lead>
            <p className={styles.quiet}>{m.redoCorrectionsNote}</p>
          </>
        )}
      </ConfirmDialog>
    ),
    reset: redo.reset,
  };
}

/** 外部查询一行的「全部重新查询」：已确定的匹配也重查（R4），红色警告写明后果。 */
export function useRequeryAllAction(block: string | null, resetRetry: () => void): RedoAction {
  const m = useMessages(curationMessages);
  const [open, setOpen] = useState(false);
  const preview = useRedoPreview(open);
  const requery = useRequeryAll();
  useMutationToast(requery, { key: "query-row", success: (result) => m.albumsQueued(result.data.count), failure: false });
  const data = preview.data;
  const unavailable = data !== undefined && !data.query.available ? (data.query.reason ?? m.queryUnavailable) : null;
  return {
    option: { value: "all", label: m.requeryAll, tooltip: block ?? m.requeryTip, disabled: block !== null },
    open: () => { requery.reset(); setOpen(true); },
    dialog: (
      <ConfirmDialog
        open={open}
        title={m.requeryQuestion}
        confirmLabel={m.requeryAll}
        pending={requery.isPending}
        confirmDisabled={data === undefined || unavailable !== null || data.query.all === 0}
        error={requery.isError ? <FailureNotice error={requery.error} context="write" messages={redoFailureMessages} /> : undefined}
        onCancel={() => setOpen(false)}
        onConfirm={() => {
          resetRetry();
          requery.mutate(undefined, { onSuccess: () => setOpen(false) });
        }}
      >
        {data === undefined ? (
          <PreviewState preview={preview} />
        ) : unavailable !== null ? (
          <p>{m.sentence(unavailable)}</p>
        ) : (
          <>
            <Lead count={data.query.all} unit={m.albumsUnit}>{m.requeryLead}</Lead>
            {data.query.excluded > 0 ? <p className={styles.quiet}>{m.requeryExcluded(data.query.excluded)}</p> : null}
            <Caution>{m.requeryCaution}</Caution>
          </>
        )}
      </ConfirmDialog>
    ),
    reset: requery.reset,
  };
}

type JudgementMode = "unsettled" | "all";

/** 二选一的一项：整块可点，名称、涉及项数、一句范围说明。 */
function Choice({ value, current, name, count, note, onPick }: { value: JudgementMode; current: JudgementMode; name: string; count: number; note: string; onPick: (value: JudgementMode) => void }) {
  return (
    <label className={styles.choice}>
      <input type="radio" name="judgement-mode" value={value} checked={current === value} onChange={() => onPick(value)} />
      <span className={styles.choiceName}>{name}</span>
      <span className={styles.choiceCount}>{messagesFor(curationMessages).itemsCount(count)}</span>
      <span className={styles.choiceNote}>{note}</span>
    </label>
  );
}

/** 模型判断一行的「全部重新判断」：一个按钮，确认框里二选一（R5），全部重判用红色警告。 */
export function useRedoJudgementsAction(block: string | null, resetRetry: () => void): RedoAction {
  const m = useMessages(curationMessages);
  const [open, setOpen] = useState(false);
  const [mode, setMode] = useState<JudgementMode>("unsettled");
  const preview = useRedoPreview(open);
  const redo = useRedoJudgements();
  useMutationToast(redo, { key: "judgement-row", success: (result) => m.judgementQueued(result.data.count), failure: false });
  const data = preview.data;
  const count = data === undefined ? 0 : mode === "all" ? data.judgement.all : data.judgement.unsettled;
  return {
    option: { value: "all", label: m.rejudgeAll, tooltip: block ?? m.rejudgeTip, disabled: block !== null },
    open: () => { redo.reset(); setMode("unsettled"); setOpen(true); },
    dialog: (
      <ConfirmDialog
        open={open}
        title={m.rejudgeQuestion}
        confirmLabel={m.rejudge}
        pending={redo.isPending}
        confirmDisabled={data === undefined || count === 0}
        error={redo.isError ? <FailureNotice error={redo.error} context="write" messages={redoFailureMessages} /> : undefined}
        onCancel={() => setOpen(false)}
        onConfirm={() => {
          resetRetry();
          redo.mutate(mode, { onSuccess: () => setOpen(false) });
        }}
      >
        {data === undefined ? <PreviewState preview={preview} /> : <JudgementChoices data={data} mode={mode} onPick={setMode} />}
      </ConfirmDialog>
    ),
    reset: redo.reset,
  };
}

function JudgementChoices({ data, mode, onPick }: { data: RedoPreviewDTO; mode: JudgementMode; onPick: (value: JudgementMode) => void }) {
  const m = useMessages(curationMessages);
  return (
    <>
      <fieldset className={styles.choices}>
        <legend>
          <VisuallyHidden>{m.rejudgeMode}</VisuallyHidden>
        </legend>
        <Choice value="unsettled" current={mode} name={m.rejudgeUnsettled} count={data.judgement.unsettled} note={m.rejudgeUnsettledNote} onPick={onPick} />
        <Choice value="all" current={mode} name={m.rejudgeAllMode} count={data.judgement.all} note={m.rejudgeAllNote} onPick={onPick} />
      </fieldset>
      {mode === "all" ? (
        <>
          {data.judgement.untraceable > 0 ? <p className={styles.quiet}>{m.untraceable(data.judgement.untraceable)}</p> : null}
          <Caution>{m.rejudgeCaution}</Caution>
        </>
      ) : null}
    </>
  );
}
