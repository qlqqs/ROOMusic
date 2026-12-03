import type { StewardActivity } from "../../features/steward";
import { formatCount } from "../../shared/lib/number";
import { CountBadge } from "../../shared/ui";
import styles from "./steward-marks.module.css";

/** 入口记号的说明（读屏经 aria-describedby 读到；记号本身是装饰）：存在的几种状态，用分号连起来；都没有时是空字符串。 */
export function stewardStatusText({ running, awaiting, unread }: StewardActivity): string {
  return [running ? "正在回答" : null, awaiting > 0 ? `${formatCount(awaiting)} 项修改等待你确认` : null, unread > 0 ? `${formatCount(unread)} 个对话有新回答` : null]
    .filter((part) => part !== null)
    .join("；");
}

/**
 * 管家入口图标上的记号：有对话在回答时图标外一圈转动的金色弧线（减少动态效果时是静止的整圈）；右上角是等你确认的项数，
 * 没有项数而有新回答时是圆点（数字优先于圆点）。size 是外圈的直径。
 */
export function StewardMarks({ activity, size, variant }: { activity: StewardActivity; size: number; variant: "topbar" | "tabbar" }) {
  const { running, awaiting, unread } = activity;
  return (
    <>
      {running ? (
        <svg className={styles.ring} data-variant={variant} width={size} height={size} viewBox="0 0 36 36" aria-hidden="true">
          <circle cx="18" cy="18" r="16.5" pathLength="100" />
        </svg>
      ) : null}
      {awaiting > 0 ? (
        <span className={styles.count} data-variant={variant} aria-hidden="true">
          <CountBadge count={awaiting > 99 ? "99+" : awaiting} />
        </span>
      ) : unread > 0 ? (
        <span className={styles.dot} data-variant={variant} aria-hidden="true" />
      ) : null}
    </>
  );
}
