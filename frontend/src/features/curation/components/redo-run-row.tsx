import { ArchiveRestore, Globe, PenLine, Repeat, RotateCcw, Scale, ScanLine, Square, type LucideIcon } from "lucide-react";
import { useState, type ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, Notice, ProcessAction, ProcessRow, useMutationToast } from "../../../shared/ui";
import type { RedoPreviewDTO, RedoRunDTO, RedoRunMode, RedoStage } from "../api/decoders";
import { useCurationProgress, useCurationSettings } from "../hooks/use-curation";
import { useCancelRedoRun, useRedoPreview, useStartRedoRun } from "../hooks/use-redo";
import { redoStageName as stageName, redoStageUnit as stageUnit } from "../redo-flow";
import { Caution, redoFailureMessages } from "./redo-actions";
import styles from "./redo.module.css";

const stageIcon: Record<RedoStage, LucideIcon> = { backup: ArchiveRestore, reset: RotateCcw, scan: ScanLine, corrections: PenLine, query: Globe, judgement: Scale };
const modeName: Record<RedoRunMode, string> = { keep_settled: "保留已确定的结果", redo_settled: "撤销全部整理，从头重做" };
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
  if (run.state === "running") {
    const current = run.stages.find((stage) => stage.state === "running");
    if (current === undefined) return "正在准备";
    const left = current.remaining === null || stageUnit[current.name] === "" ? "" : `（剩余 ${formatCount(current.remaining)} ${stageUnit[current.name]}）`;
    // 进行中的 reason 是这一步在等什么（每日额度、模型暂停等）。
    return `第 ${formatCount(run.stage_index + 1)}/${formatCount(run.stages.length)} 步 ${stageName[current.name]}${left}${run.reason === null ? "" : ` · ${run.reason}`}`;
  }
  const when = run.finished_at === null ? "" : `${formatDateTime(run.finished_at)} `;
  const failed = resetFailed(run);
  if (run.state === "succeeded") return failed === 0 ? `${when}完成` : `${when}完成 · ${formatCount(failed)} 项未能撤销，已直接清除`;
  if (run.state === "canceled") return `${when}已停止`;
  // 原因写在行下方的提示里。
  return `${when}未完成`;
}

/** 确认框里一步的范围：模型不能用或外部查询停用时写“跳过”与原因。 */
function stageScope(stage: RedoStage, mode: RedoRunMode, data: RedoPreviewDTO): { scope: string; skipped: boolean } {
  if (stage === "backup") return { scope: "备份整个曲库，作为恢复用的退路", skipped: false };
  if (stage === "reset") return { scope: `撤销 ${formatCount(data.reset.operations)} 项整理操作`, skipped: false };
  if (stage === "scan") return { scope: "重新读取每个文件", skipped: false };
  if (stage === "query") {
    if (!data.query.available) return { scope: `跳过：${data.query.reason ?? "外部查询停用"}`, skipped: true };
    return mode === "keep_settled" ? { scope: `未确定的 ${formatCount(data.query.unsettled)} 张`, skipped: false } : { scope: "全部专辑从头匹配", skipped: false };
  }
  if (!data.model.available) return { scope: `跳过：${data.model.reason ?? "整理模型不可用"}`, skipped: true };
  if (stage === "corrections") return mode === "keep_settled" ? { scope: `${formatCount(data.corrections.scopes)} 个目录`, skipped: false } : { scope: "全部目录", skipped: false };
  return mode === "keep_settled" ? { scope: `无结论的 ${formatCount(data.judgement.unsettled)} 项`, skipped: false } : { scope: "重做后新产生的待定项", skipped: false };
}

function RunDialog({ mode, onClose }: { mode: RedoRunMode | null; onClose: () => void }) {
  const preview = useRedoPreview(mode !== null);
  const start = useStartRedoRun();
  const data = preview.data;
  const shown = mode ?? "keep_settled";
  // 全新重做先做整库备份；备份做不了时不能开始。
  const noBackup = shown === "redo_settled" && data !== undefined && !data.backup.available;
  return (
    <ConfirmDialog
      open={mode !== null}
      title={`全库重扫：${modeName[shown]}？`}
      confirmLabel="开始重扫"
      pending={start.isPending}
      confirmDisabled={data === undefined || noBackup}
      error={start.isError ? <FailureNotice error={start.error} context="write" messages={redoFailureMessages} /> : preview.isError ? <FailureNotice error={preview.error} context="read" /> : undefined}
      onCancel={onClose}
      onConfirm={() => start.mutate(shown, { onSuccess: onClose })}
    >
      {data === undefined ? (
        <p className={styles.quiet}>正在统计…</p>
      ) : (
        <>
          <ol className={styles.stages} aria-label="依次执行">
            {modeStages[shown].map((stage) => {
              const { scope, skipped } = stageScope(stage, shown, data);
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
          <p className={styles.quiet}>{shown === "redo_settled" ? "上一步完成后才开始下一步；备份失败时不会撤销任何内容。" : "上一步完成后才开始下一步；扫描失败或停止时，后续步骤不再执行。"}</p>
          {shown === "redo_settled" ? (
            noBackup ? (
              <Caution>无法备份：{data.backup.reason ?? "备份不可用"}。备份可用后才能开始。</Caution>
            ) : (
              <Caution>将撤销全部整理结果，包括你手动修改的字段、合并、认领和艺人调整，结果与第一次添加曲库相同。收藏、评分、歌单和播放记录保持不变。开始后无法撤销，只能从备份恢复，恢复会同时退回备份之后的收藏、评分等改动。</Caution>
            )
          ) : null}
        </>
      )}
    </ConfirmDialog>
  );
}

function StopRun({ run }: { run: RedoRunDTO }) {
  const cancel = useCancelRedoRun();
  useMutationToast(cancel, { failure: { messages: redoFailureMessages } });
  return (
    <>
      <Button icon={<Square size={12} fill="currentColor" />} aria-label="停止全库重扫" busy={cancel.isPending} onClick={() => cancel.mutate(run.id)}>
        停止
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
      name="全库重扫"
      status={run === null ? null : runStatus(run)}
      action={
        running ? (
          <StopRun run={run} />
        ) : (
          <ProcessAction
            label="全库重扫的做法"
            options={[
              { value: "keep_settled", label: modeName.keep_settled, tooltip: "从头依次重新运行整个整理流程；已确定的匹配和结论保持不变" },
              { value: "redo_settled", label: modeName.redo_settled, tooltip: "先备份，再撤销全部整理结果（包括手动修改），然后像第一次添加曲库一样从头整理" },
            ]}
            onStart={(value) => setMode(value === "redo_settled" ? "redo_settled" : "keep_settled")}
          />
        )
      }
      feedback={run !== null && run.state === "failed" && run.reason !== null ? <Notice tone="warning">全库重扫没做完：{run.reason}</Notice> : null}
    >
      <RunDialog mode={mode} onClose={() => setMode(null)} />
    </ProcessRow>
  );
}
