import { RefreshCw } from "lucide-react";
import { StatusTag } from "../../../shared/ui";
import type { ScanMode } from "../api/decoders";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** “全部重新读取”（完整重扫）的标签；平时的扫描改动是常态，不显示。 */
export function ScanModeTag({ mode }: { mode: ScanMode }) {
  const m = useMessages(libraryMessages);
  return mode === "full" ? <StatusTag icon={<RefreshCw size={14} />}>{m.fullReread}</StatusTag> : null;
}
