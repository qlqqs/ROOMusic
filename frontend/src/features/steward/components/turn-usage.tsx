import { useId, useState } from "react";
import { formatTokens } from "../../../shared/lib/number";
import { Button } from "../../../shared/ui";
import { sumUsage, type StepUsage, type UsageTotal } from "../run/reduce";
import styles from "./turn-usage.module.css";
import { UsageRing } from "./usage-ring";

/** 模型没有给上下文长度时按管家的单次输入上限算占用。 */
export const DEFAULT_CONTEXT_WINDOW = 272_000;

function percent(part: number, whole: number): string {
  return `${Math.round((part / whole) * 100)}%`;
}

/** 不含缓存的输入：接口的输入含缓存读取与缓存创建，照 sub2api 拆开写，四项之和是总量。 */
export function uncachedInput(usage: UsageTotal & { input: number }): number {
  return Math.max(0, usage.input - (usage.cached ?? 0) - (usage.cacheWrite ?? 0));
}

/** 缓存读取一项的文字：数，有输入时括号里写命中率（缓存读取 ÷ 全部输入）。 */
export function cacheReadText(cached: number, input: number | null): string {
  return `${formatTokens(cached)}${input !== null && input > 0 ? `（命中 ${percent(cached, input)}）` : ""}`;
}

/** 说明各行：输入（不含缓存）、输出（推理）、缓存读取（命中率）、缓存创建、上下文占用；未知的行或括号里的部分省略。 */
export function usageLines(usage: UsageTotal, contextWindow: number): string[] {
  const lines: string[] = [];
  if (usage.input !== null) lines.push(`输入 ${formatTokens(uncachedInput({ ...usage, input: usage.input }))}`);
  if (usage.output !== null) lines.push(`输出 ${formatTokens(usage.output)}${usage.reasoning !== null ? `（推理 ${formatTokens(usage.reasoning)}）` : ""}`);
  if (usage.cached !== null) lines.push(`缓存读取 ${cacheReadText(usage.cached, usage.input)}`);
  if (usage.cacheWrite !== null) lines.push(`缓存创建 ${formatTokens(usage.cacheWrite)}`);
  if (usage.lastInput !== null) lines.push(`上下文占用 ${percent(usage.lastInput, contextWindow)}`);
  return lines;
}

/**
 * 回合末尾的用量：一个小圆环（这一轮的上下文占用），悬停时提示各行说明；点击（或聚焦后按回车）展开同样的各行，再按一次收起。
 * 用量全未知的回合不显示；不知道上下文占用时圆环是空的。
 */
export function TurnUsage({ usage, contextLength }: { usage: readonly StepUsage[]; contextLength: number | null }) {
  const total = sumUsage(usage);
  const window = contextLength ?? DEFAULT_CONTEXT_WINDOW;
  const lines = total === null ? [] : usageLines(total, window);
  const [open, setOpen] = useState(false);
  const detailId = useId();
  if (lines.length === 0) return null;
  return (
    <div className={styles.usage}>
      <Button
        variant="icon"
        size="sm"
        icon={<UsageRing ratio={(total?.lastInput ?? 0) / window} size={14} />}
        label="本轮用量"
        tooltip={lines.join("，")}
        aria-expanded={open}
        aria-controls={open ? detailId : undefined}
        onClick={() => setOpen(!open)}
      />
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
