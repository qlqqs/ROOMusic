import { RefreshCw } from "lucide-react";
import { StatusTag } from "../../../shared/ui";
import type { ScanMode } from "../api/decoders";

/** “全部重新读取”（完整重扫）的标签；平时的扫描改动是常态，不显示。 */
export function ScanModeTag({ mode }: { mode: ScanMode }) {
  return mode === "full" ? <StatusTag icon={<RefreshCw size={14} />}>全部重新读取</StatusTag> : null;
}
