import styles from "./count-badge.module.css";

/** 计数徽标（待处理数等）。数字的含义由旁边的文字或读屏名说明；label 给出时作为读屏文字替换数字。 */
export function CountBadge({ count, label }: { count: number | string; label?: string }) {
  return (
    <span className={styles.badge} aria-label={label} role={label === undefined ? undefined : "img"}>
      {count}
    </span>
  );
}
