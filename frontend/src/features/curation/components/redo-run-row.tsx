import { ArchiveRestore, Globe, type LucideIcon, PenLine, Repeat, RotateCcw, Scale, ScanLine, Square } from "lucide-react";
import { type ReactNode, useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, Notice, ProcessAction, ProcessRow, useMutationToast } from "../../../shared/ui";
import type { CurationSettingsDTO, RedoPreviewDTO, RedoRunDTO, RedoRunMode, RedoStage } from "../api/decoders";
import { useCurationProgress, useCurationSettings } from "../hooks/use-curation";
import { useCancelRedoRun, useRedoPreview, useStartRedoRun } from "../hooks/use-redo";
import { redoStageLeft, redoStageName as stageName } from "../redo-flow";
import { Caution, layerState, redoFailureMessages } from "./redo-actions";
import styles from "./redo.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

const stageIcon: Record<RedoStage, LucideIcon> = { backup: ArchiveRestore, reset: RotateCcw, scan: ScanLine, corrections: PenLine, query: Globe, judgement: Scale };
const modeName: Record<RedoRunMode, string> = { get keep_settled() { return messagesFor(curationMessages).modeKeep; }, get redo_settled() { return messagesFor(curationMessages).modeRedo; } };
const modeStages: Record<RedoRunMode, readonly RedoStage[]> = {
  keep_settled: ["scan", "corrections", "query", "judgement"],
  redo_settled: ["backup", "reset", "scan", "corrections", "query", "judgement"],
};

/** 撤销一步里没能撤销、改由清扫直接清除的操作数。 */
function resetFailed(run: RedoRunDTO): number {
  return run.reset?.failed.reduce((sum, item) => sum + item.count, 0) ?? 0;
}

/** 现状：进行中写第几步、哪一步、还剩多少；结束了写时间与结果，没做完写原因。 */
function runStatus(run: RedoRunDTO): ReactNode {
  const m = messagesFor(curationMessages);
  if (run.state === "running") {
    const current = run.stages.find((stage) => stage.state === "running");
    if (current === undefined) return m.preparing;
    const stageLeft = redoStageLeft(current.name, current.remaining);
    const left = stageLeft === null ? "" : m.stageLeftParen(stageLeft);
    // 进行中的 reason 是这一步在等什么（每日额度、模型暂停等）。
    return m.stepOf(run.stage_index + 1, run.stages.length, stageName[current.name], left, run.reason);
  }
  const when = run.finished_at === null ? "" : `${formatDateTime(run.finished_at)} `;
  const failed = resetFailed(run);
  // 因模型某层关闭而跳过的步骤，后端带了说明，接在结果后面。
  const skipped = run.stages.flatMap((stage) => (stage.state === "skipped" && stage.reason !== undefined ? [stage.reason] : []));
  const note = skipped.length === 0 ? "" : m.skippedStagesNote(skipped.join(m.listSeparator));
  if (run.state === "succeeded") return (failed === 0 ? m.finishedAt(when) : m.finishedWithFailures(when, failed)) + note;
  if (run.state === "canceled") return m.stoppedAtTime(when);
  // 原因写在行下方的提示里。
  return m.incompleteAt(when);
}

/** 确认框里一步的范围：模型不能用或外部查询停用时写“跳过”与原因。 */
function stageScope(stage: RedoStage, mode: RedoRunMode, data: RedoPreviewDTO, settings: CurationSettingsDTO | undefined): { scope: string; skipped: boolean } {
  const m = messagesFor(curationMessages);
  if (stage === "backup") return { scope: m.scopeBackup, skipped: false };
  if (stage === "reset") return { scope: m.scopeReset(data.reset.operations), skipped: false };
  if (stage === "scan") return { scope: m.scopeScan, skipped: false };
  if (stage === "query") {
    if (!data.query.available) return { scope: m.skippedBecause(data.query.reason ?? m.queryDisabled), skipped: true };
    return mode === "keep_settled" ? { scope: m.scopeQueryUnsettled(data.query.unsettled), skipped: false } : { scope: m.scopeQueryAll, skipped: false };
  }
  if (!data.model.available) return { scope: m.skippedBecause(data.model.reason ?? m.modelUnavailableShort), skipped: true };
  // 模型两层：关着的跳过，暂停的照常列出范围，后面注明要等继续（与后端 redoLayerCondition 一致）。
  const layer = stage === "corrections" ? "correction" : "judgement";
  const name = layer === "correction" ? m.modelCorrection : m.modelJudgement;
  const state = settings === undefined ? null : layerState(settings, layer);
  if (state === "off") return { scope: m.skippedBecause(m.layerOff(name)), skipped: true };
  const scope =
    stage === "corrections"
      ? mode === "keep_settled" ? m.scopeFolders(data.corrections.scopes) : m.scopeAllFolders
      : mode === "keep_settled" ? m.scopeJudgementUnsettled(data.judgement.unsettled) : m.scopeJudgementNew;
  return { scope: state === "paused" ? m.waitsWhilePaused(scope, name) : scope, skipped: false };
}

function RunDialog({ mode, onClose }: { mode: RedoRunMode | null; onClose: () => void }) {
  const m = useMessages(curationMessages);
  const preview = useRedoPreview(mode !== null);
  const settings = useCurationSettings();
  const start = useStartRedoRun();
  const data = preview.data;
  const shown = mode ?? "keep_settled";
  // 全新重做先做整库备份；备份做不了时不能开始。
  const noBackup = shown === "redo_settled" && data !== undefined && !data.backup.available;
  return (
    <ConfirmDialog
      open={mode !== null}
      title={m.redoQuestion(modeName[shown])}
      confirmLabel={m.startRedo}
      pending={start.isPending}
      confirmDisabled={data === undefined || noBackup}
      error={start.isError ? <FailureNotice error={start.error} context="write" messages={redoFailureMessages} /> : preview.isError ? <FailureNotice error={preview.error} context="read" /> : undefined}
      onCancel={onClose}
      onConfirm={() => start.mutate(shown, { onSuccess: onClose })}
    >
      {data === undefined ? (
        <p className={styles.quiet}>{m.counting}</p>
      ) : (
        <>
          <ol className={styles.stages} aria-label={m.stagesInOrder}>
            {modeStages[shown].map((stage) => {
              const { scope, skipped } = stageScope(stage, shown, data, settings.data);
              const Icon = stageIcon[stage];
              return (
                <li key={stage} className={styles.stage} data-skipped={skipped ? "" : undefined}>
                  <span className={styles.stageIcon} aria-hidden="true">
                    <Icon size={14} />
                  </span>
                  <span className={styles.stageName}>{stageName[stage]}</span>
                  <span className={styles.stageScope}>{scope}</span>
                </li>
              );
            })}
          </ol>
          <p className={styles.quiet}>{shown === "redo_settled" ? m.redoOrderNoteRedo : m.redoOrderNoteKeep}</p>
          {shown === "redo_settled" ? (
            noBackup ? (
              <Caution>{m.cannotBackup(data.backup.reason ?? m.backupUnavailable)}</Caution>
            ) : (
              <Caution>{m.redoCaution}</Caution>
            )
          ) : null}
        </>
      )}
    </ConfirmDialog>
  );
}

function StopRun({ run }: { run: RedoRunDTO }) {
  const m = useMessages(curationMessages);
  const cancel = useCancelRedoRun();
  useMutationToast(cancel, { failure: { messages: redoFailureMessages } });
  return (
    <>
      <Button icon={<Square size={12} fill="currentColor" />} aria-label={m.stopRedo} busy={cancel.isPending} onClick={() => cancel.mutate(run.id)}>
        {m.stop}
      </Button>
    </>
  );
}

/**
 * “全库处理”表里的全库重扫（排在每天自动扫描上面）：从头依次跑程序扫描、模型修正、外部查询、模型判断。
 * 做法下拉加“开始”：默认“保留已确定的结果”（重新查询没定的、只重判没定论的）；可选“撤销全部整理，从头重做”（ADR 0013），
 * 先整库备份、撤销全部整理结果再跑上面四步，确认框列出要撤销的操作数并警告只能从备份恢复，备份不可用时不能开始。
 * 进行中时现状写第几步（共几步）与剩余数，操作换成“停止”按钮；完成后有没能撤销、改由清扫清除的操作时写出条数。没配模型或模型层暂停时照样能跑，模型的两步跳过（确认框写明）。
 * 从未打开过自动整理时不显示（那时自动整理收成一行）。
 */
export function RedoRunRow() {
  const m = useMessages(curationMessages);
  const settings = useCurationSettings();
  const progress = useCurationProgress(settings.data);
  const [mode, setMode] = useState<RedoRunMode | null>(null);
  const neverEnabled = settings.data !== undefined && !settings.data.enabled && settings.data.enabled_at === null;
  const data = progress.data;
  if (neverEnabled || data === undefined) return null;
  const run = data.redo_run;
  const running = run?.state === "running";
  return (
    <ProcessRow
      icon={<Repeat size={16} />}
      name={m.fullRedo}
      status={run === null ? null : runStatus(run)}
      action={
        running ? (
          <StopRun run={run} />
        ) : (
          <ProcessAction
            label={m.fullRedoMethod}
            options={[
              { value: "keep_settled", label: modeName.keep_settled, tooltip: m.keepTip },
              { value: "redo_settled", label: modeName.redo_settled, tooltip: m.redoTip },
            ]}
            onStart={(value) => setMode(value === "redo_settled" ? "redo_settled" : "keep_settled")}
          />
        )
      }
      feedback={run !== null && run.state === "failed" && run.reason !== null ? <Notice tone="warning">{m.redoUnfinished(run.reason)}</Notice> : null}
    >
      <RunDialog mode={mode} onClose={() => setMode(null)} />
    </ProcessRow>
  );
}
