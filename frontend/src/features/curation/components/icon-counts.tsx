import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import styles from "./curation-sections.module.css";
import { punct } from "../../../shared/i18n";

/**
 * 自动整理统计行右侧的一组图标计数：每项是图标加数，名字写在提示和读屏名里，项与项之间只留空隙、不用分隔符。
 * 为 0 的项整项转灰；unit 只进读屏名（例如“个目录”）；display 是数的简写（例如“3.2M”），精确值写在提示和读屏名里；
 * extra 是跟在数后面的次要文字（例如缓存率），同样进读屏名。
 */
export function IconCounts({ grid = false, children }: { /** 两列网格（例如今天用量的两行四格），各列的图标上下对齐；不设时一行排开、放不下换行。 */ grid?: boolean; children: ReactNode }) {
  return (
    <span className={styles.iconCounts} data-grid={grid ? "" : undefined}>
      {children}
    </span>
  );
}

export function IconCount({ icon, label, count, unit = "", display, extra }: { icon: ReactNode; label: string; count: number; unit?: string; display?: string; extra?: string }) {
  const exact = `${formatCount(count)}${unit === "" ? "" : ` ${unit}`}`;
  return (
    <span
      className={styles.iconCount}
      data-zero={count === 0 ? "" : undefined}
      title={display === undefined ? label : `${label} ${exact}`}
      role="img"
      aria-label={`${label} ${exact}${extra === undefined ? "" : `${punct().clause}${extra}`}`}
    >
      {icon}
      <span aria-hidden="true">{display ?? formatCount(count)}</span>
      {extra === undefined ? null : (
        <span className={styles.iconCountExtra} aria-hidden="true">
          {extra}
        </span>
      )}
    </span>
  );
}
