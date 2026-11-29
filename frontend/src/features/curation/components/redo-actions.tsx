import { TriangleAlert } from "lucide-react";
import { useState, type ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Button, ConfirmDialog, FailureNotice, VisuallyHidden, type ProcessOption, useMutationToast } from "../../../shared/ui";
import type { CurationProgressDTO, RedoPreviewDTO } from "../api/decoders";
import { useRedoCorrections, useRedoJudgements, useRedoPreview, useRequeryAll } from "../hooks/use-redo";
import styles from "./redo.module.css";

/** 全库重做接口的错误码说明（其余按通用说法）。 */
export const redoFailureMessages = {
  redo_running: "正在全库重扫，做完或停止后再用。",
  scan_running: "正在扫描，等扫描结束再开始。",
  model_unavailable: "整理模型现在用不了。",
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

/** 红色警告：写明后果，排在确认框正文最后。 */
export function Caution({ children }: { children: ReactNode }) {
  return (
    <p className={styles.caution}>
      <TriangleAlert size={14} aria-hidden="true" />
      <span>{children}</span>
    </p>
  );
}

/** 全库重扫进行中时，各行单独的全部重做停用（Q4）。 */
export function redoLock(progress: CurationProgressDTO): string | null {
  return progress.redo_run?.state === "running" ? "正在全库重扫，做完或停止后再用" : null;
}

/** 模型环节能不能用（R7）：没配模型或模型层暂停时，模型的全部重做停用；到每日上限或临时退避只是排队等。 */
export function modelBlock(model: CurationProgressDTO["model"]): string | null {
  if (!model.configured) return "还没配置整理模型";
  if (model.pause_kind === "configuration" || model.pause_kind === "empty_replies") return "模型层已暂停";
  if (model.state === "paused" && model.pause_kind !== "daily_limit" && model.pause_kind !== "temporary") return "模型层已暂停";
  return null;
}

/** 数量还在读或读不到时，确认框里写一句，确认按钮停用。 */
function PreviewState({ preview }: { preview: ReturnType<typeof useRedoPreview> }) {
  if (preview.isError) return <FailureNotice error={preview.error} context="read" action={<Button onClick={() => void preview.refetch()}>重试</Button>} />;
  return <p className={styles.quiet}>正在统计…</p>;
}

/** 一个全部重做：做法下拉里的一项（选中后“开始”打开确认框）、行内的确认框、行下方的结果提示，由所在的行分别摆放。 */
export type RedoAction = { option: ProcessOption; open: () => void; dialog: ReactNode; reset: () => void };

/** 模型修正一行的「全部重新修正」：所有目录交给模型重做（R3）。 */
export function useRedoCorrectionsAction(block: string | null, resetRetry: () => void): RedoAction {
  const [open, setOpen] = useState(false);
  const preview = useRedoPreview(open);
  const redo = useRedoCorrections();
  // 结果弹在顶部；失败留在确认对话框里。
  useMutationToast(redo, { key: "correction-row", success: (result) => `已排上 ${formatCount(result.data.count)} 个目录，模型稍后重新修正。`, failure: false });
  const data = preview.data;
  return {
    option: { value: "all", label: "全部重新修正", tooltip: block ?? "所有目录交给模型重新修正，换了模型或怀疑修正不对时用", disabled: block !== null },
    open: () => { redo.reset(); setOpen(true); },
    dialog: (
      <ConfirmDialog
        open={open}
        title="全部重新修正？"
        confirmLabel="全部重新修正"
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
            <Lead count={data.corrections.scopes} unit="个目录">交给模型重新修正，排在平时的整理之后。</Lead>
            <p className={styles.quiet}>新结果出来前，页面照常显示原来的修正；人工改过的不受影响。</p>
          </>
        )}
      </ConfirmDialog>
    ),
    reset: redo.reset,
  };
}

/** 外部查询一行的「全部重新查询」：已确定的匹配也重查（R4），红色警告写明后果。 */
export function useRequeryAllAction(block: string | null, resetRetry: () => void): RedoAction {
  const [open, setOpen] = useState(false);
  const preview = useRedoPreview(open);
  const requery = useRequeryAll();
  useMutationToast(requery, { key: "query-row", success: (result) => `已排上 ${formatCount(result.data.count)} 张，结果由后台写回。`, failure: false });
  const data = preview.data;
  const unavailable = data !== undefined && !data.query.available ? (data.query.reason ?? "外部查询现在用不了") : null;
  return {
    option: { value: "all", label: "全部重新查询", tooltip: block ?? "所有专辑重新向外部资料库查询，包括已经确定的匹配", disabled: block !== null },
    open: () => { requery.reset(); setOpen(true); },
    dialog: (
      <ConfirmDialog
        open={open}
        title="全部重新查询？"
        confirmLabel="全部重新查询"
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
          <p>{unavailable}。</p>
        ) : (
          <>
            <Lead count={data.query.all} unit="张专辑">重新向外部资料库查询，排在平时的整理之后。</Lead>
            {data.query.excluded > 0 ? <p className={styles.quiet}>人工选定、驳回的，管家写的和靠模型找到的 {formatCount(data.query.excluded)} 张不动。</p> : null}
            <Caution>已经确定的匹配也会重查，可能换成别的版本；查到别的专辑组时保留原来的匹配，记一条冲突。外部资料库每秒只能查一次，要很久。</Caution>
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
      <span className={styles.choiceCount}>{formatCount(count)} 项</span>
      <span className={styles.choiceNote}>{note}</span>
    </label>
  );
}

/** 模型判断一行的「全部重新判断」：一个按钮，确认框里二选一（R5），全部重判用红色警告。 */
export function useRedoJudgementsAction(block: string | null, resetRetry: () => void): RedoAction {
  const [open, setOpen] = useState(false);
  const [mode, setMode] = useState<JudgementMode>("unsettled");
  const preview = useRedoPreview(open);
  const redo = useRedoJudgements();
  useMutationToast(redo, { key: "judgement-row", success: (result) => `已放回 ${formatCount(result.data.count)} 项，模型稍后重新判断。`, failure: false });
  const data = preview.data;
  const count = data === undefined ? 0 : mode === "all" ? data.judgement.all : data.judgement.unsettled;
  return {
    option: { value: "all", label: "全部重新判断", tooltip: block ?? "让模型重新判断：只重判没定论的，或者模型判过的全部重判", disabled: block !== null },
    open: () => { redo.reset(); setMode("unsettled"); setOpen(true); },
    dialog: (
      <ConfirmDialog
        open={open}
        title="全部重新判断？"
        confirmLabel="重新判断"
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
  return (
    <>
      <fieldset className={styles.choices}>
        <legend>
          <VisuallyHidden>重新判断的方式</VisuallyHidden>
        </legend>
        <Choice value="unsettled" current={mode} name="只重判没定论的" count={data.judgement.unsettled} note="搁置的和模型拿不准的；已经执行的结论不动。" onPick={onPick} />
        <Choice value="all" current={mode} name="全部重判，结论变了才替换" count={data.judgement.all} note="模型判过的名字、艺人对应、艺人合并和专辑并入；人定的不重判，新结论拿不准时保留原来的。" onPick={onPick} />
      </fieldset>
      {mode === "all" ? (
        <>
          {data.judgement.untraceable > 0 ? <p className={styles.quiet}>{formatCount(data.judgement.untraceable)} 项找不到当初执行的操作，不重判。</p> : null}
          <Caution>结论变了会先撤销原来的结果再执行新结论；之后人工改过的也会被覆盖，包括人工换上的艺人对应。</Caution>
        </>
      ) : null}
    </>
  );
}
