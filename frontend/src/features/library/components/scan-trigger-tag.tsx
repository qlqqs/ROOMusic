import { CircleArrowUp, CircleHelp, Clock, Hand, type LucideIcon } from "lucide-react";
import { useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { ScanTrigger } from "../api/decoders";
import styles from "./scan-history-section.module.css";
import { messagesFor } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

const triggerText: Record<ScanTrigger, string> = { get manual() { return messagesFor(libraryMessages).triggerManual; }, get scheduled() { return messagesFor(libraryMessages).triggerScheduled; }, get upgrade() { return messagesFor(libraryMessages).triggerUpgrade; }, get unknown() { return messagesFor(libraryMessages).triggerUnknown; } };

const triggerIcons: Record<ScanTrigger, LucideIcon> = { manual: Hand, scheduled: Clock, upgrade: CircleArrowUp, unknown: CircleHelp };

/** 扫描详情页头里的触发方式：图标加文字。 */
export function ScanTriggerLabel({ trigger, className }: { trigger: ScanTrigger; className?: string | undefined }) {
  const Icon = triggerIcons[trigger];
  return (
    <span className={className}>
      <Icon size={14} aria-hidden="true" />
      {triggerText[trigger]}
    </span>
  );
}

/** 扫描记录里的触发方式：只放图标，说法在悬停提示与读屏文字里。 */
export function ScanTriggerIcon({ trigger }: { trigger: ScanTrigger }) {
  const text = triggerText[trigger];
  const tip = useTooltip(text);
  const Icon = triggerIcons[trigger];
  return (
    <span className={styles.trigger} {...tip.triggerProps}>
      <Icon size={16} aria-hidden="true" />
      <VisuallyHidden>{text}</VisuallyHidden>
      {tip.tooltip}
    </span>
  );
}
