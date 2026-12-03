import { cx } from "../lib/class-names";
import styles from "./meter.module.css";

export type MeterPart = { key: string; value: number; pattern?: "solid" | "light" | "stripe" | "muted" };

type MeterProps = {
  /** 读屏名，如“扫描进度”。 */
  label: string;
  /** 读屏读到的数值文字，如“已处理 120 / 300”；不给时读百分比。 */
  valueText?: string;
  thin?: boolean;
} & ({ value: number; max: number; parts?: never } | { parts: readonly MeterPart[]; max: number; value?: never });

const percent = (value: number, max: number) => (max <= 0 ? 0 : Math.min(100, Math.max(0, (value / max) * 100)));

/**
 * 计量条：单值是进度条（role="progressbar"，带最小、最大与当前值）；分段（parts）是一张带名字的图（role="img"），各段宽度按占 max 的比例。
 * 外观见 meter.module.css。
 */
export function Meter(props: MeterProps) {
  const { label, valueText, thin = false, max } = props;
  if (props.parts !== undefined) {
    return (
      <div className={cx(styles.track, thin && styles.thin)} role="img" aria-label={valueText === undefined ? label : `${label}：${valueText}`}>
        {props.parts.map((part) => (
          <span key={part.key} className={styles.fill} data-pattern={part.pattern ?? "solid"} style={{ width: `${percent(part.value, max)}%` }} />
        ))}
      </div>
    );
  }
  const now = Math.min(max, Math.max(0, props.value));
  return (
    <div
      className={cx(styles.track, thin && styles.thin)}
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={max}
      aria-valuenow={now}
      aria-valuetext={valueText}
    >
      <span className={styles.fill} style={{ width: `${percent(now, max)}%` }} />
    </div>
  );
}
