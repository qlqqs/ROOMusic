import { CircleArrowUp, CircleHelp, Clock, Hand } from "lucide-react";
import { StatusTag, useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { ScanTrigger } from "../api/decoders";
import styles from "./scan-history-section.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 在扫描记录上标明自动发起的来源。 */
export function ScanTriggerTag({ trigger }: { trigger: ScanTrigger }) {
  const m = useMessages(libraryMessages);
  if (trigger !== "scheduled" && trigger !== "upgrade") return null;
  return <StatusTag icon={<Clock size={14} />}>{trigger === "upgrade" ? m.afterUpgrade : m.automatic}</StatusTag>;
}

const triggerText: Record<ScanTrigger, string> = { get manual() { return messagesFor(libraryMessages).triggerManual; }, get scheduled() { return messagesFor(libraryMessages).triggerScheduled; }, get upgrade() { return messagesFor(libraryMessages).triggerUpgrade; }, get unknown() { return messagesFor(libraryMessages).triggerUnknown; } };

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
