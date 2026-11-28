import { Play, RefreshCw, Square } from "lucide-react";
import { Button, FailureNotice, QueryContent, SettingRow, Skeleton } from "../../../shared/ui";
import { useActiveScan } from "../hooks/use-active-scan";
import { summarizeRoots, useRoots } from "../hooks/use-roots";
import { useBeginScan, useCancelScan } from "../hooks/use-scan-commands";
import { scanFailureMessages } from "./root-messages";
import { ActiveScan } from "./active-scan";
import { ScanScheduleControl } from "./scan-schedule-control";
import { StartScanFeedback } from "./start-scan-feedback";

/**
 * “全库处理”卡片里扫描的两行（卡片由曲库页拼装，后面接自动整理的几行）：有活动扫描时显示它并链接到详情，没有时一行写明两种扫描的区别，
 * 右侧是“完整重扫”（每个文件重新读取）与本页唯一的主要按钮“开始扫描”。还没有启用的目录时两个按钮不可用，说明先添加目录。
 * 新建的扫描（202）就地显示在这一行：阶段、进度、详情链接与“停止扫描”图标；已有扫描在运行（200）时不新建，提示并链接到那一个。
 * 第二行是“每天自动扫描”的开关与整点，不论有没有扫描在运行都显示。开始扫描的结果紧跟在这两行后面。
 */
export function ScanRows() {
  const active = useActiveScan();
  const roots = useRoots();
  const { start, begin } = useBeginScan();
  const pendingMode = start.isPending ? start.variables : null;
  // 目录列表还没读到时按有目录处理，按钮不先禁用再放开。
  const noRoots = roots.data !== undefined && summarizeRoots(roots.data).active === 0;

  return (
    <>
      <QueryContent query={active} loading={<Skeleton label="正在加载扫描状态" lines={2} />}>
        {(scan) =>
          scan === null ? (
            <SettingRow
              label="扫描"
              description={noRoots ? "还没有可以扫描的目录，先在上面添加音乐目录。" : "开始扫描只读取有变化的文件；完整重扫重新读取每个文件，升级后或改了标签却没被发现时用。"}
              plainLabel
            >
              <Button icon={<RefreshCw size={16} />} busy={start.isPending} disabled={noRoots} onClick={() => begin("full")}>
                {pendingMode === "full" ? "正在开始…" : "完整重扫"}
              </Button>
              <Button variant="primary" icon={<Play size={16} />} busy={start.isPending} disabled={noRoots} onClick={() => begin()}>
                {pendingMode === "incremental" ? "正在开始…" : "开始扫描"}
              </Button>
            </SettingRow>
          ) : (
            <ActiveScan scan={scan} detailLink actions={<StopScan scanId={scan.id} requested={scan.cancel_requested_at !== null} />} />
          )
        }
      </QueryContent>
      <ScanScheduleControl />
      <StartScanFeedback start={start} begin={begin} />
    </>
  );
}

/** 扫描行里的“停止扫描”：请求被接受后按钮停用并改名“正在停止”，终态以后续读取为准；失败就近提示。 */
function StopScan({ scanId, requested }: { scanId: string; requested: boolean }) {
  const cancel = useCancelScan(scanId);
  return (
    <>
      <Button variant="icon" icon={<Square size={14} />} label={requested ? "正在停止扫描" : "停止扫描"} busy={cancel.isPending} disabled={requested} onClick={() => cancel.mutate()} />
      {cancel.isError ? <FailureNotice error={cancel.error} context="write" messages={scanFailureMessages} /> : null}
    </>
  );
}
