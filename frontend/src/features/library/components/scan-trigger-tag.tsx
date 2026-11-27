import { Clock } from "lucide-react";
import { StatusTag } from "../../../shared/ui";
import type { ScanTrigger } from "../api/decoders";

/** 在扫描记录上标明自动发起的来源。 */
export function ScanTriggerTag({ trigger }: { trigger: ScanTrigger }) {
  if (trigger !== "scheduled" && trigger !== "upgrade") return null;
  return <StatusTag icon={<Clock size={14} />}>{trigger === "upgrade" ? "升级后" : "自动"}</StatusTag>;
}
