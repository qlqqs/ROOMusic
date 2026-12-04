import { ArrowRight, ChevronDown, CircleCheck, Hand, X } from "lucide-react";
import { type ReactNode, useLayoutEffect, useRef, useState } from "react";
import { StatusTag, useTooltip } from "../../../shared/ui";
import type { PlanOutcomeDTO } from "../api/decoders";
import styles from "./plan-outcome.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

const kindTitles: Readonly<Record<PlanOutcomeDTO["kind"], string>> = {
  get keep() { return messagesFor(stewardMessages).okKeep; },
  get adopt() { return messagesFor(stewardMessages).okAdopt; },
  get set() { return messagesFor(stewardMessages).okSet; },
  get step() { return messagesFor(stewardMessages).okStep; },
};

/** 一个值块：上面一行小字说明这个值的去留（图标与“保留”“不采用”“现在”“改为”），下面是值，只按文本显示。 */
function ValueCard({ tone, caption, value }: { tone: "chosen" | "dropped" | "before"; caption: string; value: string | undefined }) {
  const m = useMessages(stewardMessages);
  const icon = tone === "chosen" ? <CircleCheck size={14} aria-hidden="true" /> : tone === "dropped" ? <X size={14} aria-hidden="true" /> : null;
  return (
    <div className={styles.card} data-tone={tone}>
      <span className={styles.caption}>
        {icon}
        {caption}
      </span>
      <span className={styles.value}>{value === undefined || value === "" ? m.emptyParen : value}</span>
    </div>
  );
}

function ExpandToggle({ expanded, onToggle }: { expanded: boolean; onToggle: () => void }) {
  const m = useMessages(stewardMessages);
  const label = expanded ? m.collapse : m.expandFull;
  const tip = useTooltip(label);
  return (
    <>
      <button type="button" className={styles.toggle} aria-label={label} aria-expanded={expanded} onClick={onToggle} {...tip.triggerProps}>
        <ChevronDown size={15} aria-hidden="true" />
      </button>
      {tip.tooltip}
    </>
  );
}

function Arrow() {
  return <ArrowRight className={styles.arrow} size={16} aria-hidden="true" />;
}

function Body({ outcome }: { outcome: PlanOutcomeDTO }): ReactNode {
  const m = useMessages(stewardMessages);
  switch (outcome.kind) {
    case "keep":
      return (
        <div className={styles.pair} data-kind="keep">
          <ValueCard tone="chosen" caption={m.keep} value={outcome.current} />
          {outcome.other === undefined || outcome.other === "" ? null : (
            <ValueCard tone="dropped" caption={outcome.source === undefined || outcome.source === "" ? m.notAdopted : m.notAdoptedFrom(outcome.source)} value={outcome.other} />
          )}
        </div>
      );
    case "adopt":
      return (
        <div className={styles.pair}>
          <ValueCard tone="before" caption={m.now} value={outcome.current} />
          <Arrow />
          <ValueCard tone="chosen" caption={outcome.source === undefined || outcome.source === "" ? m.okAdopt : m.adoptFrom(outcome.source)} value={outcome.next} />
        </div>
      );
    case "set":
      return (
        <div className={styles.pair}>
          <ValueCard tone="before" caption={m.now} value={outcome.current} />
          <Arrow />
          <ValueCard tone="chosen" caption={m.changeTo} value={outcome.next} />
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
 * 需要你先做一步（带手势图标的第一步，之后的一步）。标题行写“改法”、情况名与字段名；值长（多人署名）时最多显示 3 行，
 * 标题行末尾的箭头一起展开。值由后端按数据填入，步骤文字来自模型，都只按文本显示。
 */
export function PlanOutcome({ outcome }: { outcome: PlanOutcomeDTO }) {
  const m = useMessages(stewardMessages);
  const title = kindTitles[outcome.kind];
  const ref = useRef<HTMLElement>(null);
  const [expanded, setExpanded] = useState(false);
  const [overflowing, setOverflowing] = useState(false);

  // 值最多 3 行；任一值超出时标题行给一个“展开”，几个值一起展开，便于对照。宽度变化后重新判断。
  useLayoutEffect(() => {
    const section = ref.current;
    if (section === null || expanded) return;
    const values = Array.from(section.querySelectorAll<HTMLElement>(`.${styles.value}`));
    const measure = () => setOverflowing(values.some((value) => value.scrollHeight > value.clientHeight + 1));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    values.forEach((value) => observer.observe(value));
    return () => observer.disconnect();
  }, [outcome, expanded]);

  return (
    <section ref={ref} className={styles.outcome} aria-label={m.approachFor(title)} data-kind={outcome.kind} data-expanded={expanded ? "" : undefined}>
      <header className={styles.head}>
        <StatusTag>{m.approach}</StatusTag>
        <span className={styles.kind}>{title}</span>
        {outcome.field === undefined || outcome.field === "" ? null : <span className={styles.field}>{outcome.field}</span>}
        {overflowing || expanded ? <ExpandToggle expanded={expanded} onToggle={() => setExpanded((value) => !value)} /> : null}
      </header>
      <Body outcome={outcome} />
    </section>
  );
}
