import { Link } from "@tanstack/react-router";
import { Folder, RefreshCw } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { FlowStep, type FlowStepLinkProps } from "../../../shared/ui";
import { useActiveScan } from "../hooks/use-active-scan";
import { summarizeRoots, useRoots } from "../hooks/use-roots";
import { useScanHistory } from "../hooks/use-scan-history";
import { progressPercent } from "../scan-progress";

/** 曲库流程条的前两步：目录（启用的个数与监听方式，有停用的另写）与扫描（进行中写百分比，否则写最近一次的结束时间）；都切到“目录与扫描”。 */
export function LibraryFlowSteps() {
  const roots = useRoots();
  const activeScan = useActiveScan();
  const history = useScanHistory(1);
  const summary = roots.data === undefined ? null : summarizeRoots(roots.data);
  const active = roots.data?.filter((root) => root.status === "active") ?? [];
  // 监听方式只按已知的算：首次扫描前是 null，不写。
  const realtime = active.filter((root) => root.scan_watch_mode === "realtime").length;
  const scheduled = active.filter((root) => root.scan_watch_mode === "scheduled").length;
  const watchText = realtime + scheduled === 0 ? "" : scheduled === 0 ? "实时监听" : realtime === 0 ? "定时扫描" : `${formatCount(realtime)} 个实时监听`;
  const rootsText =
    summary === null
      ? null
      : summary.active === 0 && summary.disabled === 0
        ? "还没有目录"
        : `${formatCount(summary.active)} 个${watchText === "" ? "" : `，${watchText}`}${summary.disabled > 0 ? `，${formatCount(summary.disabled)} 个已停用` : ""}`;
  const scan = activeScan.data;
  const last = history.data?.items[0];
  const percent = scan === undefined || scan === null ? null : progressPercent(scan);
  const scanText =
    scan === undefined
      ? null
      : scan !== null
        ? percent === null
          ? "正在准备"
          : `正在扫描 ${percent}%`
        : last === undefined || last.finished_at === null
          ? history.data === undefined
            ? null
            : "还没有扫描过"
          : `${formatDateTime(last.finished_at)} 完成`;
  const toDirs = (props: FlowStepLinkProps) => <Link to="/settings/library" search={{}} {...props} />;
  return (
    <>
      <FlowStep icon={<Folder size={16} />} name="目录" value={rootsText} valueText={rootsText ?? "读取中"} tone={summary !== null && summary.active === 0 ? "attention" : "default"} renderLink={toDirs} />
      <FlowStep icon={<RefreshCw size={16} />} name="扫描" value={scanText} valueText={scanText ?? "读取中"} tone={scan ? "active" : "default"} renderLink={toDirs} />
    </>
  );
}
