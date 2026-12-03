import { useId, useState } from "react";
import { useTooltip } from "../../../shared/ui";
import { sumUsage, type StepUsage, type UsageTotal } from "../run/reduce";
import styles from "./turn-usage.module.css";
import { UsageRing } from "./usage-ring";

/** 模型没有给上下文长度时按管家的单次输入上限算占用。 */
export const DEFAULT_CONTEXT_WINDOW = 272_000;

/** 计数：一万以上用“万”、保留一位小数，以下直接写。 */
export function formatTokens(count: number): string {
  return count >= 10_000 ? `${(count / 10_000).toFixed(1)} 万` : String(count);
}

function percent(part: number, whole: number): string {
  return `${Math.round((part / whole) * 100)}%`;
}

/** 三行说明：输入（缓存命中率）、输出（推理）、上下文占用；未知的行或括号里的部分省略。 */
export function usageLines(usage: UsageTotal, contextWindow: number): string[] {
  const lines: string[] = [];
  if (usage.input !== null) lines.push(`输入 ${formatTokens(usage.input)}${usage.cached !== null && usage.input > 0 ? `（缓存命中 ${percent(usage.cached, usage.input)}）` : ""}`);
  if (usage.output !== null) lines.push(`输出 ${formatTokens(usage.output)}${usage.reasoning !== null ? `（推理 ${formatTokens(usage.reasoning)}）` : ""}`);
  if (usage.lastInput !== null) lines.push(`上下文占用 ${percent(usage.lastInput, contextWindow)}`);
  return lines;
}

/**
 * 回合末尾的用量：一个小圆环（这一轮的上下文占用），悬停时提示三行说明；点击（或聚焦后按回车）展开同样的三行，再按一次收起。
 * 用量全未知的回合不显示；不知道上下文占用时圆环是空的。
 */
export function TurnUsage({ usage, contextLength }: { usage: readonly StepUsage[]; contextLength: number | null }) {
  const total = sumUsage(usage);
  const window = contextLength ?? DEFAULT_CONTEXT_WINDOW;
  const lines = total === null ? [] : usageLines(total, window);
  const [open, setOpen] = useState(false);
  const detailId = useId();
  const tip = useTooltip(lines.length === 0 ? undefined : lines.join("，"));
  if (lines.length === 0) return null;
  return (
    <div className={styles.usage}>
      <button type="button" className={styles.toggle} aria-label="本轮用量" aria-expanded={open} aria-controls={open ? detailId : undefined} onClick={() => setOpen(!open)} {...tip.triggerProps}>
        <UsageRing ratio={(total?.lastInput ?? 0) / window} size={14} />
      </button>
      {tip.tooltip}
      {open ? (
        <p id={detailId} className={styles.detail}>
          {lines.map((line) => (
            <span key={line}>{line}</span>
          ))}
        </p>
      ) : null}
    </div>
  );
}
