import { cx } from "../lib/class-names";
import styles from "./meter.module.css";
import { punct } from "../i18n";

export type MeterPart = { key: string; value: number; pattern?: "solid" | "light" | "stripe" | "muted" };

type MeterProps = {
  /** 读屏名，如“扫描进度”。 */
  label: string;
  /** 读屏读到的数值文字，如“已处理 120 / 300”；不给时读百分比。 */
  valueText?: string;
  thin?: boolean;
  /** muted：没有成功结束的进度，填充换成中性色；warning：快用满的用量（管家上下文），填充换成警示色。 */
  tone?: "accent" | "muted" | "warning";
} & ({ /** null：还没有进度数据（正在准备），只有轨道。 */ value: number | null; max: number; parts?: never } | { parts: readonly MeterPart[]; max: number; value?: never });

const percent = (value: number, max: number) => (max <= 0 ? 0 : Math.min(100, Math.max(0, (value / max) * 100)));

/**
 * 计量条：单值是进度条（role="progressbar"，带最小、最大与当前值）；分段（parts）是一张带名字的图（role="img"），各段宽度按占 max 的比例。
 * 外观见 meter.module.css。
 */
export function Meter(props: MeterProps) {
  const { label, valueText, thin = false, tone = "accent", max } = props;
  if (props.parts !== undefined) {
    return (
      <div className={cx(styles.track, thin && styles.thin)} data-tone={tone} role="img" aria-label={valueText === undefined ? label : punct().labelValue(label, valueText)}>
        {props.parts.map((part) => (
          <span key={part.key} className={styles.fill} data-pattern={part.pattern ?? "solid"} style={{ width: `${percent(part.value, max)}%` }} />
        ))}
      </div>
    );
  }
  const now = props.value === null ? null : Math.min(max, Math.max(0, props.value));
  return (
    <div
      className={cx(styles.track, thin && styles.thin)}
      data-tone={tone}
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={max}
      aria-valuenow={now ?? undefined}
      aria-valuetext={valueText}
    >
      {now === null ? null : <span className={styles.fill} style={{ width: `${percent(now, max)}%` }} />}
    </div>
  );
}
