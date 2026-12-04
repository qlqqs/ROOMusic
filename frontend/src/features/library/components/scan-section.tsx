import { Link } from "@tanstack/react-router";
import { ScanLine, Square } from "lucide-react";
import { type ReactNode, useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, ProcessAction, ProcessRow, useMutationToast } from "../../../shared/ui";
import type { ScanDTO } from "../api/decoders";
import { useActiveScan } from "../hooks/use-active-scan";
import { summarizeRoots, useRoots } from "../hooks/use-roots";
import { useBeginScan, useCancelScan } from "../hooks/use-scan-commands";
import { useScanHistory } from "../hooks/use-scan-history";
import { progressPercent } from "../scan-progress";
import { scanPhase } from "../scan-status";
import { scanFailureMessages } from "./root-messages";
import { StartScanFeedback } from "./start-scan-feedback";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 最近一次扫描结束的说法：时间加结果。 */
const finishedWord: Record<Exclude<ScanDTO["status"], "running">, string> = {
  get succeeded() { return messagesFor(libraryMessages).lastDone; },
  get failed() { return messagesFor(libraryMessages).lastFailed; },
  get canceled() { return messagesFor(libraryMessages).lastStopped; },
  get incomplete() { return messagesFor(libraryMessages).lastIncomplete; },
};

/**
 * “全库处理”表里程序扫描的一行（表由曲库页拼装，后面接自动整理的几行）。
 * 现状是进行中的百分比（链到详情）或最近一次的结束时间与结果；操作是做法下拉加“开始”：默认“扫描改动”（只读新增、改动和删除的文件），
 * 可选“全部重新扫描”（每个文件都重读，先确认），作用写在“开始”的悬停提示里。进行中时操作换成“停止”按钮（读屏名“停止扫描”）。
 * 还没有启用的目录时现状写明先添加目录，下拉与“开始”停用。开始扫描的结果、停止失败的提示排在这一行下方。
 * 每天自动扫描是单独的一行（ScanScheduleControl），由曲库页排在表的最后。
 * expectScan：全库重扫正在备份或撤销、下一步就是扫描（由曲库页传入），这时没有活动扫描也轮询，扫描一开始这一行就显示进度。
 */
export function ScanRows({ expectScan = false }: { expectScan?: boolean }) {
  const m = useMessages(libraryMessages);
  const active = useActiveScan(expectScan);
  const roots = useRoots();
  const history = useScanHistory(1);
  const { start, begin } = useBeginScan();
  const [confirmFull, setConfirmFull] = useState(false);
  const noRoots = roots.data !== undefined && summarizeRoots(roots.data).active === 0;
  const scan = active.data;
  const last = history.data?.items[0];

  let status: ReactNode;
  let action: ReactNode = null;
  if (active.isError) {
    status = m.scanStatusLoadFailed;
    action = <Button variant="outline" onClick={() => void active.refetch()}>{m.retry}</Button>;
  } else if (scan === undefined) {
    status = m.loadingEllipsis;
  } else if (scan !== null) {
    const percent = progressPercent(scan);
    const stopping = scanPhase(scan) === "cancel_requested";
    status = (
      <Link to="/settings/library/scans/$scanId" params={{ scanId: scan.id }}>
        {stopping ? m.stopping : percent === null ? m.preparing : m.scanningPercent(percent)}
      </Link>
    );
    action = <StopScan scanId={scan.id} requested={scan.cancel_requested_at !== null} />;
  } else {
    status = noRoots ? (
      m.addFolderFirst
    ) : last === undefined || last.status === "running" || last.finished_at === null ? (
      history.data === undefined ? null : m.neverScanned
    ) : (
      <Link to="/settings/library/scans/$scanId" params={{ scanId: last.id }}>
        {formatDateTime(last.finished_at)} {finishedWord[last.status]}
      </Link>
    );
    action = (
      <ProcessAction
        label={m.scanMethod}
        options={[
          { value: "incremental", label: m.scanChanges, tooltip: m.scanChangesTooltip },
          { value: "full", label: m.rescanAll, tooltip: m.rescanAllTooltip },
        ]}
        disabled={noRoots}
        busy={start.isPending}
        busyText={m.startingScan}
        onStart={(mode) => (mode === "full" ? setConfirmFull(true) : begin())}
      />
    );
  }

  return (
    <ProcessRow icon={<ScanLine size={16} />} name={m.programScan} status={status} action={action} feedback={<StartScanFeedback start={start} begin={begin} />}>
      <ConfirmDialog
        open={confirmFull}
        title={m.rescanAllQuestion}
        confirmLabel={m.rescanAll}
        pending={start.isPending}
        onCancel={() => setConfirmFull(false)}
        onConfirm={() => start.mutate("full", { onSettled: () => setConfirmFull(false) })}
      >
        <p>{m.rescanAllBody1}</p>
        <p>{m.rescanAllBody2}</p>
      </ConfirmDialog>
    </ProcessRow>
  );
}

/** “停止扫描”：请求被接受后按钮停用并改名“正在停止扫描”，终态以后续读取为准；失败提示排在扫描行下方。 */
function StopScan({ scanId, requested }: { scanId: string; requested: boolean }) {
  const m = useMessages(libraryMessages);
  const cancel = useCancelScan(scanId);
  useMutationToast(cancel, { failure: { messages: scanFailureMessages } });
  return (
    <>
      <Button icon={<Square size={12} fill="currentColor" />} aria-label={requested ? m.stoppingScan : m.stopScan} busy={cancel.isPending} disabled={requested} onClick={() => cancel.mutate()}>
        {m.stop}
      </Button>
    </>
  );
}
