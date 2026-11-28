import { Link } from "@tanstack/react-router";
import { MoreHorizontal, Play, RefreshCw, Square } from "lucide-react";
import { useState, type ReactNode } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, MenuButton, ProcessRow } from "../../../shared/ui";
import type { ScanDTO } from "../api/decoders";
import { useActiveScan } from "../hooks/use-active-scan";
import { summarizeRoots, useRoots } from "../hooks/use-roots";
import { useBeginScan, useCancelScan } from "../hooks/use-scan-commands";
import { useScanHistory } from "../hooks/use-scan-history";
import { progressPercent } from "../scan-progress";
import { scanPhase } from "../scan-status";
import { scanFailureMessages } from "./root-messages";
import { ScanScheduleControl } from "./scan-schedule-control";
import { StartScanFeedback } from "./start-scan-feedback";

/** 最近一次扫描结束的说法：时间加结果。 */
const finishedWord: Record<Exclude<ScanDTO["status"], "running">, string> = {
  succeeded: "完成",
  failed: "失败",
  canceled: "已停止",
  incomplete: "没扫完",
};

/**
 * “全库处理”表里扫描的两行（表由曲库页拼装，后面接自动整理的几行）。
 * 扫描：现状是进行中的百分比（链到详情）或最近一次的结束时间与结果；操作是“扫描改动”（只读新增、改动和删除的文件）与“更多操作”菜单里的
 * “全部重新读取…”（每个文件都重读，先确认）。进行中时操作换成“停止扫描”图标。还没有启用的目录时只写一句，不放按钮。
 * 第二行是每天自动扫描。开始扫描的结果、停止失败的提示都排在扫描这一行下方。
 */
export function ScanRows() {
  const active = useActiveScan();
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
    status = "无法读取扫描状态";
    action = <Button onClick={() => void active.refetch()}>重试</Button>;
  } else if (scan === undefined) {
    status = "正在读取…";
  } else if (scan !== null) {
    const percent = progressPercent(scan);
    const stopping = scanPhase(scan) === "cancel_requested";
    status = (
      <Link to="/settings/library/scans/$scanId" params={{ scanId: scan.id }}>
        {stopping ? "正在停止" : percent === null ? "正在准备" : `正在扫描 ${percent}%`}
      </Link>
    );
    action = <StopScan scanId={scan.id} requested={scan.cancel_requested_at !== null} />;
  } else if (noRoots) {
    status = "还没有目录，先在上面添加";
  } else {
    status =
      last === undefined || last.status === "running" || last.finished_at === null ? (
        history.data === undefined ? null : "还没有扫描过"
      ) : (
        <Link to="/settings/library/scans/$scanId" params={{ scanId: last.id }}>
          {formatDateTime(last.finished_at)} {finishedWord[last.status]}
        </Link>
      );
    action = (
      <>
        <Button variant="primary" icon={<Play size={16} />} busy={start.isPending && start.variables === "incremental"} disabled={start.isPending} onClick={() => begin()}>
          扫描改动
        </Button>
        <MenuButton
          label="扫描的更多操作"
          iconOnly
          icon={<MoreHorizontal size={18} />}
          actions={[{ id: "full", label: "全部重新读取…", icon: <RefreshCw size={16} />, disabled: start.isPending, onSelect: () => setConfirmFull(true) }]}
        />
      </>
    );
  }

  return (
    <>
      <ProcessRow icon={<RefreshCw size={16} />} name="扫描" status={status} action={action} feedback={<StartScanFeedback start={start} begin={begin} />}>
        <ConfirmDialog
          open={confirmFull}
          title="全部重新读取？"
          confirmLabel="全部重新读取"
          pending={start.isPending}
          onCancel={() => setConfirmFull(false)}
          onConfirm={() => start.mutate("full", { onSettled: () => setConfirmFull(false) })}
        >
          <p>不管文件有没有变，都重新读取每个文件的标签、重新整理每张专辑，比平时的扫描慢很多。读出来的内容没变的专辑，自动整理不会重做。</p>
          <p>改了标签却没被发现，或者怀疑曲库数据不对时用；程序升级后不需要。</p>
        </ConfirmDialog>
      </ProcessRow>
      <ScanScheduleControl />
    </>
  );
}

/** “停止扫描”：请求被接受后按钮停用并改名“正在停止扫描”，终态以后续读取为准；失败提示排在扫描行下方。 */
function StopScan({ scanId, requested }: { scanId: string; requested: boolean }) {
  const cancel = useCancelScan(scanId);
  return (
    <>
      <Button variant="icon" icon={<Square size={14} />} label={requested ? "正在停止扫描" : "停止扫描"} busy={cancel.isPending} disabled={requested} onClick={() => cancel.mutate()} />
      {cancel.isError ? <FailureNotice error={cancel.error} context="write" messages={scanFailureMessages} /> : null}
    </>
  );
}
