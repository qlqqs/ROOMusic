import { TriangleAlert } from "lucide-react";
import { useState, type ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { ConfirmDialog, FailureNotice, LoadFailure, type ProcessOption, useMutationToast, VisuallyHidden } from "../../../shared/ui";
import type { CurationProgressDTO, RedoPreviewDTO } from "../api/decoders";
import { useRedoCorrections, useRedoJudgements, useRedoPreview, useRequeryAll } from "../hooks/use-redo";
import styles from "./redo.module.css";

/** 全库重做接口的错误码说明（其余按通用说法）。 */
export const redoFailureMessages = {
  redo_running: "正在全库重扫，完成或停止后才能使用。",
  scan_running: "正在扫描，请等待扫描结束后再开始。",
  model_unavailable: "整理模型当前不可用。",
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
  return progress.redo_run?.state === "running" ? "正在全库重扫，完成或停止后才能使用" : null;
}

/** 模型环节能不能用（R7）：没配模型或模型层暂停时，模型的全部重做停用；到每日上限或临时退避只是排队等。 */
export function modelBlock(model: CurationProgressDTO["model"]): string | null {
  if (!model.configured) return "尚未配置整理模型";
  if (model.pause_kind === "configuration" || model.pause_kind === "empty_replies") return "模型层已暂停";
  if (model.state === "paused" && model.pause_kind !== "daily_limit" && model.pause_kind !== "temporary") return "模型层已暂停";
  return null;
}

/** 数量还在读或读不到时，确认框里写一句，确认按钮停用。 */
function PreviewState({ preview }: { preview: ReturnType<typeof useRedoPreview> }) {
  if (preview.isError) return <LoadFailure error={preview.error} context="read" onRetry={preview.refetch} title="无法统计数量" />;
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
  useMutationToast(redo, { key: "correction-row", success: (result) => `已将 ${formatCount(result.data.count)} 个目录加入队列，模型稍后将重新修正`, failure: false });
  const data = preview.data;
  return {
    option: { value: "all", label: "全部重新修正", tooltip: block ?? "将所有目录交给模型重新修正，适用于更换模型或怀疑修正有误时", disabled: block !== null },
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
            <Lead count={data.corrections.scopes} unit="个目录">交给模型重新修正，排在日常整理之后。</Lead>
            <p className={styles.quiet}>新结果产生前，页面照常显示原有修正；人工修改的内容不受影响。</p>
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
  useMutationToast(requery, { key: "query-row", success: (result) => `已将 ${formatCount(result.data.count)} 张专辑加入队列，结果将由后台写入`, failure: false });
  const data = preview.data;
  const unavailable = data !== undefined && !data.query.available ? (data.query.reason ?? "外部查询当前不可用") : null;
  return {
    option: { value: "all", label: "全部重新查询", tooltip: block ?? "所有专辑重新向外部来源查询，包括已确定的匹配", disabled: block !== null },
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
            <Lead count={data.query.all} unit="张专辑">重新向外部来源查询，排在日常整理之后。</Lead>
            {data.query.excluded > 0 ? <p className={styles.quiet}>人工选定或驳回的、管家写入的以及通过模型找到的 {formatCount(data.query.excluded)} 张专辑保持不变。</p> : null}
            <Caution>已确定的匹配也会重新查询，可能更换为其他发行；查到其他发行组时保留原有匹配，并记录一条冲突。外部来源每秒只能查询一次，耗时较长。</Caution>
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
  useMutationToast(redo, { key: "judgement-row", success: (result) => `已将 ${formatCount(result.data.count)} 项重新加入队列，模型稍后将重新判断`, failure: false });
  const data = preview.data;
  const count = data === undefined ? 0 : mode === "all" ? data.judgement.all : data.judgement.unsettled;
  return {
    option: { value: "all", label: "全部重新判断", tooltip: block ?? "让模型重新判断：只重新判断无结论的项，或重新判断模型判断过的全部项", disabled: block !== null },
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
        <Choice value="unsettled" current={mode} name="只重新判断无结论的项" count={data.judgement.unsettled} note="已搁置和模型无法确定的项；已执行的结论保持不变。" onPick={onPick} />
        <Choice value="all" current={mode} name="全部重新判断，结论变化时才替换" count={data.judgement.all} note="模型判断过的名称、艺人匹配、艺人合并和专辑合并；人工决定的项不重新判断，新结论无法确定时保留原结论。" onPick={onPick} />
      </fieldset>
      {mode === "all" ? (
        <>
          {data.judgement.untraceable > 0 ? <p className={styles.quiet}>{formatCount(data.judgement.untraceable)} 项找不到当初执行的操作，不重判。</p> : null}
          <Caution>结论变化时，会先撤销原结果再执行新结论；之后人工修改的内容也会被覆盖，包括人工更换的艺人匹配。</Caution>
        </>
      ) : null}
    </>
  );
}
