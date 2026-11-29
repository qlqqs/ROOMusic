import { ArrowRight, CircleCheck, Hand, X } from "lucide-react";
import type { ReactNode } from "react";
import type { PlanOutcomeDTO } from "../api/decoders";
import styles from "./plan-outcome.module.css";

const kindTitles: Readonly<Record<PlanOutcomeDTO["kind"], string>> = {
  keep: "保留现值",
  adopt: "改用外部写法",
  set: "改成新值",
  step: "需要你先做一步",
};

/** 一个值块：上面一行小字说明这个值的去留（图标与“保留”“不采用”“现在”“改为”），下面是值。值是模型写的文字，只按文本显示。 */
function ValueCard({ tone, caption, value }: { tone: "chosen" | "dropped" | "before"; caption: string; value: string | undefined }) {
  const icon = tone === "chosen" ? <CircleCheck size={14} aria-hidden="true" /> : tone === "dropped" ? <X size={14} aria-hidden="true" /> : null;
  return (
    <div className={styles.card} data-tone={tone}>
      <span className={styles.caption}>
        {icon}
        {caption}
      </span>
      <span className={styles.value}>{value === undefined || value === "" ? "（空）" : value}</span>
    </div>
  );
}

function Arrow() {
  return <ArrowRight className={styles.arrow} size={16} aria-hidden="true" />;
}

function Body({ outcome }: { outcome: PlanOutcomeDTO }): ReactNode {
  switch (outcome.kind) {
    case "keep":
      return (
        <div className={styles.pair} data-kind="keep">
          <ValueCard tone="chosen" caption="保留" value={outcome.current} />
          {outcome.other === undefined || outcome.other === "" ? null : (
            <ValueCard tone="dropped" caption={outcome.source === undefined || outcome.source === "" ? "不采用" : `不采用 · ${outcome.source}`} value={outcome.other} />
          )}
        </div>
      );
    case "adopt":
      return (
        <div className={styles.pair}>
          <ValueCard tone="before" caption="现在" value={outcome.current} />
          <Arrow />
          <ValueCard tone="chosen" caption={outcome.source === undefined || outcome.source === "" ? "改用外部写法" : `改用 ${outcome.source}`} value={outcome.next} />
        </div>
      );
    case "set":
      return (
        <div className={styles.pair}>
          <ValueCard tone="before" caption="现在" value={outcome.current} />
          <Arrow />
          <ValueCard tone="chosen" caption="改为" value={outcome.next} />
        </div>
      );
    case "step":
      return (
        <ol className={styles.steps}>
          <li>
            <span className={styles.badge} data-tone="you">
              <Hand size={13} aria-hidden="true" />
            </span>
            <span>{outcome.step}</span>
          </li>
          {outcome.then === undefined || outcome.then === "" ? null : (
            <li>
              <span className={styles.badge}>2</span>
              <span>{outcome.then}</span>
            </li>
          )}
        </ol>
      );
  }
}

/**
 * 改法（管家提出修改时附带的 outcome）：一眼看清这一项最后的结果，按四种情况各用一个图形模板——
 * 保留现值（保留的值绿框加圆圈对勾，不采用的值淡化加 ✕）、改用外部写法与改成新值（现在 → 改后，改后的值绿框），
 * 需要你先做一步（带手势图标的第一步，之后的一步）。标题行写“改法”、情况名与字段名。所有文字来自模型，只按文本显示。
 */
export function PlanOutcome({ outcome }: { outcome: PlanOutcomeDTO }) {
  const title = kindTitles[outcome.kind];
  return (
    <section className={styles.outcome} aria-label={`改法：${title}`} data-kind={outcome.kind}>
      <header className={styles.head}>
        <span className={styles.label}>改法</span>
        <span className={styles.kind}>{title}</span>
        {outcome.field === undefined || outcome.field === "" ? null : <span className={styles.field}>{outcome.field}</span>}
      </header>
      <Body outcome={outcome} />
    </section>
  );
}
