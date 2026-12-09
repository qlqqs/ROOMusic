import { useTooltip, VisuallyHidden } from "../../../shared/ui";
import styles from "./fresh-mark.module.css";
import { useMessages } from "../../../shared/i18n";
import { personalMessages } from "../messages";

/** 每日推荐里“你还没怎么听过”的歌：标题前一个金色小圆点，说法在悬停提示与读屏文字里。 */
export function FreshMark() {
  const m = useMessages(personalMessages);
  const tip = useTooltip(m.dailyMixFresh);
  return (
    <span className={styles.mark} {...tip.triggerProps}>
      <span className={styles.dot} aria-hidden="true" />
      <VisuallyHidden>{m.dailyMixFresh}</VisuallyHidden>
      {tip.tooltip}
    </span>
  );
}
