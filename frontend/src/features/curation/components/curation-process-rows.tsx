import { Link } from "@tanstack/react-router";
import { Globe, PenLine, Scale, Wand } from "lucide-react";
import { useState } from "react";
import { Button, ConfirmDialog, FailureNotice, ProcessAction, ProcessRow, useMutationToast } from "../../../shared/ui";
import type { CorrectionProgressDTO, CurationProgressDTO } from "../api/decoders";
import { useCurationProgress, useCurationSettings } from "../hooks/use-curation";
import { useRetryCorrections } from "../hooks/use-corrections";
import { useRetryCuration } from "../hooks/use-match-decisions";
import { redoFlow, redoRowStatus } from "../redo-flow";
import { layerState, type ModelLayer, modelBlock, redoLock, useRedoCorrectionsAction, useRedoJudgementsAction, useRequeryAllAction } from "./redo-actions";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/**
 * “全库处理”表里自动整理的三行，接在程序扫描后面，按整理链的实际顺序：模型修正、外部查询、模型判断。
 * 每行的操作是做法下拉加“开始”：默认只处理搁置或没定的（重新修正、重新查询、重新判断），可选全部重做（先确认，确认框只写数量）。
 * 作用写在“开始”的悬停提示里；选中的做法没事可做时“开始”停用（悬停仍有说明）。没配模型或模型层暂停时，模型的全部重做停用并写明原因；
 * 全库重扫进行中时三个全部重做都停用，正在执行那一步对应的一行现状改写成重扫进度（全库重扫中 · 剩余数）。现状一栏只写有内容的数目。
 * 模型修正、模型判断在后台处理里关闭或暂停时，这一行的按钮停用，现状写“已关闭 · 前往开启”或“已暂停 · 前往继续”。
 * 单张专辑的重新查询与逐项的重试留在各自的位置。从未打开过自动整理时收成一行，链到后台处理。
 */
export function CurationProcessRows() {
  const m = useMessages(curationMessages);
  const settings = useCurationSettings();
  const progress = useCurationProgress(settings.data);
  const neverEnabled = settings.data !== undefined && !settings.data.enabled && settings.data.enabled_at === null;
  if (neverEnabled) {
    return (
      <ProcessRow
        icon={<Wand size={16} />}
        name={m.curation}
        status={m.off}
        action={
          <Link to="/settings/background">
            {m.goEnable}
          </Link>
        }
      />
    );
  }
  const data = progress.data;
  if (data === undefined) {
    const status = progress.isError ? m.loadFailed : m.loadingEllipsis;
    const retry = progress.isError ? <Button variant="outline" onClick={() => void progress.refetch()}>{m.retry}</Button> : undefined;
    return (
      <>
        <ProcessRow icon={<PenLine size={16} />} name={m.modelCorrection} status={status} action={retry} />
        <ProcessRow icon={<Globe size={16} />} name={m.externalQuery} status={status} />
        <ProcessRow icon={<Scale size={16} />} name={m.modelJudgement} status={status} />
      </>
    );
  }
  const lock = redoLock(data);
  const model = modelBlock(data.model);
  const flow = redoFlow(data.redo_run);
  const correction = layerState(settings.data, "correction");
  const judgement = layerState(settings.data, "judgement");
  return (
    <>
      <CorrectionRow correction={data.correction} block={lock ?? layerBlock("correction", correction) ?? model} layer={correction} redo={redoRowStatus(flow, "corrections")} />
      <QueryRow releases={data.releases} block={lock} redo={redoRowStatus(flow, "query")} />
      <JudgementRow shelved={data.model.items.shelved} block={lock ?? layerBlock("judgement", judgement) ?? model} layer={judgement} redo={redoRowStatus(flow, "judgement")} />
    </>
  );
}

/** 外部查询：未匹配与有冲突的数目（有冲突链到外部匹配）；没有可重查的时“重新查询”停用，确认框写明范围（与后端 recheckEligibleSQL 一致）。 */
function QueryRow({ releases, block, redo }: { releases: CurationProgressDTO["releases"]; block: string | null; redo: string | null }) {
  const m = useMessages(curationMessages);
  const [open, setOpen] = useState(false);
  const retry = useRetryCuration();
  useMutationToast(retry, { key: "query-row", success: (result) => m.requeryQueued(result.data.count), failure: false });
  const all = useRequeryAllAction(block, retry.reset);
  const count = releases.recheckable ?? releases.unmatched + releases.conflict;
  // 有冲突、查询出错都要人处理，点进待处理的外部来源；等待重试的会自己接着查。
  const toInbox = (text: string) => <Link to="/inbox" search={{ category: "source" }}>{text}</Link>;
  const status =
    releases.unmatched + releases.conflict + releases.try_later + releases.query_error === 0 ? null : (
      <span>
        {m.unmatchedCount(releases.unmatched)} · {releases.conflict > 0 ? toInbox(m.conflictCount(releases.conflict)) : m.conflictCount(0)}
        {releases.query_error > 0 ? <> · {toInbox(m.queryError(releases.query_error))}</> : null}
        {releases.try_later > 0 ? ` · ${m.tryLater(releases.try_later)}` : null}
      </span>
    );
  return (
    <ProcessRow
      icon={<Globe size={16} />}
      name={m.externalQuery}
      status={redo ?? status}
      action={
        <ProcessAction
          label={m.queryMethod}
          options={[
            { value: "unsettled", label: m.requery, tooltip: m.requeryUnsettledTip, disabled: count === 0 },
            all.option,
          ]}
          onStart={(value) => {
            if (value === all.option.value) all.open();
            else {
              retry.reset();
              setOpen(true);
            }
          }}
        />
      }
    >
      {all.dialog}
      <ConfirmDialog
        open={open}
        title={m.requeryUnsettledQuestion}
        confirmLabel={m.requery}
        pending={retry.isPending}
        error={retry.isError ? <FailureNotice error={retry.error} context="write" /> : undefined}
        onCancel={() => setOpen(false)}
        onConfirm={() => {
          all.reset();
          retry.mutate("releases", { onSuccess: () => setOpen(false) });
        }}
      >
        <p>{m.requeryUnsettledBody(count)}</p>
      </ConfirmDialog>
    </ProcessRow>
  );
}

/** 模型判断：搁置项（模型多次没给出可用结论）的数目；没有搁置时“重新判断”停用。逐项的重试在“自动整理 › 模型判断”的搁置项列表里。 */
function JudgementRow({ shelved, block, layer, redo }: { shelved: number; block: string | null; layer: "off" | "paused" | null; redo: string | null }) {
  const m = useMessages(curationMessages);
  const retry = useRetryCuration();
  useMutationToast(retry, { key: "judgement-row", success: (result) => m.judgementQueued(result.data.count) });
  const all = useRedoJudgementsAction(block, retry.reset);
  return (
    <ProcessRow
      icon={<Scale size={16} />}
      name={m.modelJudgement}
      status={redo ?? (layer === null ? (shelved === 0 ? null : m.shelvedCount(shelved)) : <LayerNote layer="judgement" state={layer} />)}
      action={
        <ProcessAction
          label={m.judgementMethod}
          options={[{ value: "shelved", label: m.rejudge, tooltip: m.rejudgeShelvedTip, disabled: layer !== null || shelved === 0 }, all.option]}
          busy={retry.isPending}
          busyText={m.requeueing}
          onStart={(value) => {
            if (value === all.option.value) all.open();
            else {
              all.reset();
              retry.mutate("shelved");
            }
          }}
        />
      }
    >
      {all.dialog}
    </ProcessRow>
  );
}

/** 模型修正：搁置的目录（模型三次都没给出可用结果）；拒绝率过高而暂停时写明原因，按钮是“继续修正”。两者是同一个请求，没事可做时按钮停用。 */
function CorrectionRow({ correction, block, layer, redo }: { correction: CorrectionProgressDTO; block: string | null; layer: "off" | "paused" | null; redo: string | null }) {
  const m = useMessages(curationMessages);
  const retry = useRetryCorrections();
  useMutationToast(retry, { key: "correction-row", success: m.correctionsRequeued });
  const all = useRedoCorrectionsAction(block, retry.reset);
  const paused = correction.pause_reason !== null;
  const share = correction.rejection_rate === null ? "" : m.because(`${Math.round(correction.rejection_rate * 100)}%`);
  const parts = [correction.shelved === 0 ? null : m.shelvedFolders(correction.shelved), correction.redo_waiting === 0 ? null : m.redoWaiting(correction.redo_waiting)].filter((part) => part !== null);
  const status = paused ? m.pausedRejected(share) : parts.length === 0 ? null : parts.join(" · ");
  return (
    <ProcessRow
      icon={<PenLine size={16} />}
      name={m.modelCorrection}
      status={redo ?? (layer === null ? status : <LayerNote layer="correction" state={layer} />)}
      action={
        <ProcessAction
          label={m.correctionMethod}
          options={[
            {
              value: "shelved",
              label: paused ? m.continueCorrections : m.recorrect,
              tooltip: paused ? m.continueCorrectionsTip : m.recorrectTip,
              disabled: layer !== null || (!paused && correction.shelved === 0),
            },
            all.option,
          ]}
          busy={retry.isPending}
          busyText={m.requeueing}
          onStart={(value) => {
            if (value === all.option.value) all.open();
            else {
              all.reset();
              retry.mutate();
            }
          }}
        />
      }
    >
      {all.dialog}
    </ProcessRow>
  );
}

function layerName(layer: ModelLayer): string {
  const m = messagesFor(curationMessages);
  return layer === "correction" ? m.modelCorrection : m.modelJudgement;
}

/** 这一层关着或暂停时，全部重做的停用原因。 */
function layerBlock(layer: ModelLayer, state: "off" | "paused" | null): string | null {
  const m = messagesFor(curationMessages);
  if (state === null) return null;
  return state === "off" ? m.layerOff(layerName(layer)) : m.layerPaused(layerName(layer));
}

/** 现状一栏：这一层已关闭或已暂停，链到后台处理去开启或继续。 */
function LayerNote({ layer, state }: { layer: ModelLayer; state: "off" | "paused" }) {
  const m = useMessages(curationMessages);
  return (
    <span>
      {layerBlock(layer, state)} · <Link to="/settings/background">{state === "off" ? m.goTurnOn : m.goResume}</Link>
    </span>
  );
}
