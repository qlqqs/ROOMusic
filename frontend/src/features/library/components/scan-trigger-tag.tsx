import { CircleArrowUp, CircleHelp, Clock, Hand } from "lucide-react";
import { StatusTag, useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { ScanTrigger } from "../api/decoders";
import styles from "./scan-history-section.module.css";

/** 在扫描记录上标明自动发起的来源。 */
export function ScanTriggerTag({ trigger }: { trigger: ScanTrigger }) {
  if (trigger !== "scheduled" && trigger !== "upgrade") return null;
  return <StatusTag icon={<Clock size={14} />}>{trigger === "upgrade" ? "升级后" : "自动"}</StatusTag>;
}

const triggerText: Record<ScanTrigger, string> = { manual: "手动开始", scheduled: "每天自动扫描", upgrade: "升级后自动扫描", unknown: "其他方式开始" };

/** 扫描记录里的触发方式：只放图标，说法在悬停提示与读屏文字里。 */
export function ScanTriggerIcon({ trigger }: { trigger: ScanTrigger }) {
  const text = triggerText[trigger];
  const tip = useTooltip(text);
  const Icon = trigger === "manual" ? Hand : trigger === "scheduled" ? Clock : trigger === "upgrade" ? CircleArrowUp : CircleHelp;
  return (
    <span className={styles.trigger} {...tip.triggerProps}>
      <Icon size={16} aria-hidden="true" />
      <VisuallyHidden>{text}</VisuallyHidden>
      {tip.tooltip}
    </span>
  );
}
