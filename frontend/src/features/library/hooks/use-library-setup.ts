import { progressPercent } from "../scan-progress";
import { useActiveScanSnapshot } from "./use-active-scan";
import { useRoots } from "./use-roots";

/** 目录与扫描的现状：目录数（含停用的）；正在运行的扫描的百分比（还没有进度时为 null），是否已请求停止。没有扫描时 scan 为 null。 */
export type LibrarySetup = {
  roots: number;
  scan: { percent: number | null; stopping: boolean } | null;
};

/** 概览“开始使用”清单的第一步用（管理员）：目录列表与活动扫描都读到才有值，任一项还没读到或读取失败时为 undefined。 */
export function useLibrarySetup(): LibrarySetup | undefined {
  const roots = useRoots();
  const scan = useActiveScanSnapshot();
  if (roots.data === undefined || scan.data === undefined) return undefined;
  const active = scan.data;
  return {
    roots: roots.data.length,
    scan: active === null ? null : { percent: progressPercent(active), stopping: active.cancel_requested_at !== null },
  };
}
