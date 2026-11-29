import { cx } from "../../shared/lib/class-names";
import styles from "./brand-mark.module.css";

/**
 * 品牌标志：主图标加 "ROOMusic" 文字。图标只是装饰，大小随所在位置的字号变化。
 * 图形同 logo-small.svg，内联绘制以便跟随配色：唱片用文字色、中心用底色（深色里唱片变浅），屋顶描边是强调色。
 */
export function BrandMark({ className }: { className?: string }) {
  return (
    <span className={cx(styles.mark, className)}>
      <svg viewBox="0 0 32 32" aria-hidden="true" className={styles.icon}>
        <path d="M2 13.91L16 2.17L30 13.91M28 12.24V27.83A2 2 0 0 1 26 29.83H6A2 2 0 0 1 4 27.83V12.24" className={styles.house} />
        <circle cx="16" cy="17.83" r="7.25" className={styles.disc} />
        <circle cx="16" cy="17.83" r="2.25" className={styles.label} />
      </svg>
      ROOMusic
    </span>
  );
}
