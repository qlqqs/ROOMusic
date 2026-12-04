import { Link } from "@tanstack/react-router";
import { ScanLine, Square } from "lucide-react";
import { useState, type ReactNode } from "react";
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

/** 最近一次扫描结束的说法：时间加结果。 */
const finishedWord: Record<Exclude<ScanDTO["status"], "running">, string> = {
  succeeded: "完成",
  failed: "失败",
  canceled: "已停止",
  incomplete: "未完成",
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
    status = "无法加载扫描状态";
    action = <Button variant="outline" onClick={() => void active.refetch()}>重试</Button>;
  } else if (scan === undefined) {
    status = "正在加载…";
  } else if (scan !== null) {
    const percent = progressPercent(scan);
    const stopping = scanPhase(scan) === "cancel_requested";
    status = (
      <Link to="/settings/library/scans/$scanId" params={{ scanId: scan.id }}>
        {stopping ? "正在停止" : percent === null ? "正在准备" : `正在扫描 ${percent}%`}
      </Link>
    );
    action = <StopScan scanId={scan.id} requested={scan.cancel_requested_at !== null} />;
  } else {
    status = noRoots ? (
      "还没有目录，请先在上方添加"
    ) : last === undefined || last.status === "running" || last.finished_at === null ? (
      history.data === undefined ? null : "还没有扫描过"
    ) : (
      <Link to="/settings/library/scans/$scanId" params={{ scanId: last.id }}>
        {formatDateTime(last.finished_at)} {finishedWord[last.status]}
      </Link>
    );
    action = (
      <ProcessAction
        label="程序扫描的做法"
        options={[
          { value: "incremental", label: "扫描改动", tooltip: "只读取新增、更改和删除的文件，跳过未更改的文件，速度较快" },
          { value: "full", label: "全部重新扫描", tooltip: "重新读取每个文件，速度比扫描改动慢得多" },
        ]}
        disabled={noRoots}
        busy={start.isPending}
        busyText="正在开始扫描…"
        onStart={(mode) => (mode === "full" ? setConfirmFull(true) : begin())}
      />
    );
  }

  return (
    <ProcessRow icon={<ScanLine size={16} />} name="程序扫描" status={status} action={action} feedback={<StartScanFeedback start={start} begin={begin} />}>
      <ConfirmDialog
        open={confirmFull}
        title="全部重新扫描？"
        confirmLabel="全部重新扫描"
        pending={start.isPending}
        onCancel={() => setConfirmFull(false)}
        onConfirm={() => start.mutate("full", { onSettled: () => setConfirmFull(false) })}
      >
        <p>重新扫描整个曲库。启用自动整理时，只有内容发生变化的专辑会进入模型处理。</p>
        <p>如需让模型单独重做，请使用“全部重新修正”或“全部重新判断”。</p>
      </ConfirmDialog>
    </ProcessRow>
  );
}

/** “停止扫描”：请求被接受后按钮停用并改名“正在停止扫描”，终态以后续读取为准；失败提示排在扫描行下方。 */
function StopScan({ scanId, requested }: { scanId: string; requested: boolean }) {
  const cancel = useCancelScan(scanId);
  useMutationToast(cancel, { failure: { messages: scanFailureMessages } });
  return (
    <>
      <Button icon={<Square size={12} fill="currentColor" />} aria-label={requested ? "正在停止扫描…" : "停止扫描"} busy={cancel.isPending} disabled={requested} onClick={() => cancel.mutate()}>
        停止
      </Button>
    </>
  );
}
