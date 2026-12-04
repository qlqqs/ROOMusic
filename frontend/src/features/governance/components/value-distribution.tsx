import { formatCount } from "../../../shared/lib/number";
import styles from "./value-distribution.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

/** 分布条的颜色：第一项（多数值）与计量条（Meter）同一种深金色，其余依次变浅。 */
const SHADES = ["var(--color-accent-700)", "var(--color-neutral-600)", "var(--color-neutral-500)", "var(--color-neutral-400)"];
const shadeOf = (index: number) => SHADES[Math.min(index, SHADES.length - 1)];

/**
 * 一个拿不准的字段在各曲目上的取值：有逐值曲目数时画一条分布条，图例写“值 · N 首”（只来自目录名的值写“目录名”）；
 * 没有曲目数（旧数据，等下次整理）时只列出值的标签。分布条整体是一张图，读屏名写全各值与曲目数。
 */
export function ValueDistribution({ values, counts }: { values: readonly string[]; counts: readonly number[] | null | undefined }) {
  const m = useMessages(governanceMessages);
  if (values.length === 0) return null;
  const usable = counts !== null && counts !== undefined && counts.length === values.length ? counts : null;
  if (usable === null) {
    return (
      <ul className={styles.tags} aria-label={m.vdLabel}>
        {values.map((value) => (
          <li key={value} className={styles.tag} data-tone="neutral">
            {value}
          </li>
        ))}
      </ul>
    );
  }
  const total = usable.reduce((sum, count) => sum + count, 0);
  const label = values.map((value, index) => m.vdItem(value, usable[index] === 0 ? m.vdFromFolder : m.tracksCount(formatCount(usable[index] ?? 0)))).join(m.vdJoin);
  return (
    <div className={styles.distribution}>
      {total === 0 ? null : (
        <div className={styles.bar} role="img" aria-label={m.vdAria(label)}>
          {values.map((value, index) =>
            (usable[index] ?? 0) === 0 ? null : <span key={value} style={{ width: `${((usable[index] ?? 0) / total) * 100}%`, background: shadeOf(index) }} />,
          )}
        </div>
      )}
      <ul className={styles.legend} aria-hidden={total === 0 ? undefined : true}>
        {values.map((value, index) => (
          <li key={value}>
            <span className={styles.swatch} style={{ background: shadeOf(index) }} />
            <span className={styles.value}>{value}</span> <span className={styles.count}>{usable[index] === 0 ? m.vdFolder : m.tracksCount(formatCount(usable[index] ?? 0))}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
