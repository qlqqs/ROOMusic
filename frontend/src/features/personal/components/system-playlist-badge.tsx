import { Lock } from "lucide-react";
import { useTooltip, VisuallyHidden } from "../../../shared/ui";
import styles from "./system-playlist-badge.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

/** 系统维护的歌单名字旁的锁形标记：只放图标，说明在悬停提示与读屏文字里。 */
export function SystemPlaylistBadge({ size = 16 }: { size?: number }) {
  const m = useMessages(personalMessages);
  const tip = useTooltip(m.dailyMixReadOnly);
  return (
    <span className={styles.badge} {...tip.triggerProps}>
      <Lock size={size} aria-hidden="true" />
      <VisuallyHidden>{m.dailyMixReadOnly}</VisuallyHidden>
      {tip.tooltip}
    </span>
  );
}
