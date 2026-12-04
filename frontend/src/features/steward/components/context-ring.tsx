import { useEffect, useId, useRef, useState } from "react";
import { Button, Meter } from "../../../shared/ui";
import { sumUsage, type Turn } from "../run/reduce";
import styles from "./context-ring.module.css";
import { formatTokens } from "../../../shared/lib/number";
import { cacheReadText, DEFAULT_CONTEXT_WINDOW, uncachedInput } from "./turn-usage";
import { RING_WARNING_RATIO, UsageRing } from "./usage-ring";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

function percentOf(part: number, whole: number): number {
  return Math.round((part / whole) * 100);
}

/**
 * 输入区发送键左边的上下文圆环：当前对话最近一轮的上下文占用（最后一步的输入 / 模型的上下文长度，不知道时按管家的单次输入上限）。
 * 占用到 80% 起是警示色。点开是一小块说明：占用百分比与进度条、已用 / 总量、上一轮输入（不含缓存）、输出（推理）、缓存读取与缓存创建。
 * 没有回合或用量都未知时不显示。
 */
export function ContextRing({ turns, contextLength }: { turns: readonly Turn[]; contextLength: number | null }) {
  const m = useMessages(stewardMessages);
  const [open, setOpen] = useState(false);
  const wrapper = useRef<HTMLSpanElement>(null);
  const panelId = useId();
  const usage = [...turns].reverse().map((turn) => sumUsage(turn.usage)).find((total) => total !== null && total.lastInput !== null) ?? null;
  const window = contextLength ?? DEFAULT_CONTEXT_WINDOW;
  const used = usage?.lastInput ?? null;
  const percent = used === null ? 0 : percentOf(used, window);
  const label = m.contextLabel(percent, percent >= RING_WARNING_RATIO * 100);

  // 点外面或按 Esc 收起。
  useEffect(() => {
    if (!open) return;
    const onPointer = (event: PointerEvent) => {
      if (!(wrapper.current?.contains(event.target as Node) ?? false)) setOpen(false);
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpen(false);
    };
    document.addEventListener("pointerdown", onPointer);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onPointer);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  if (usage === null || used === null) return null;
  return (
    <span ref={wrapper} className={styles.wrapper}>
      <Button
        variant="icon"
        size="sm"
        icon={<UsageRing ratio={used / window} size={20} />}
        label={label}
        aria-expanded={open}
        aria-controls={open ? panelId : undefined}
        onClick={() => setOpen((value) => !value)}
      />
      {open ? (
        <div id={panelId} className={styles.panel} role="group" aria-label={m.contextUsage}>
          <p className={styles.title}>
            <span>{m.context}</span>
            <span className={styles.number}>{percent}%</span>
          </p>
          <Meter label={m.contextUsed} value={Math.min(used, window)} max={window} valueText={`${percent}%`} thin tone={percent >= RING_WARNING_RATIO * 100 ? "warning" : "accent"} />
          <dl className={styles.rows}>
            <dt>{m.used}</dt>
            <dd>{`${formatTokens(used)} / ${formatTokens(window)}`}</dd>
            {usage.input === null ? null : (
              <>
                <dt>{m.lastInput}</dt>
                <dd>{formatTokens(uncachedInput({ ...usage, input: usage.input }))}</dd>
              </>
            )}
            {usage.output === null ? null : (
              <>
                <dt>{m.lastOutput}</dt>
                <dd>{m.outputWithReasoning(formatTokens(usage.output), usage.reasoning === null ? null : formatTokens(usage.reasoning))}</dd>
              </>
            )}
            {usage.cached === null ? null : (
              <>
                <dt>{m.lastCacheRead}</dt>
                <dd>{cacheReadText(usage.cached, usage.input)}</dd>
              </>
            )}
            {usage.cacheWrite === null ? null : (
              <>
                <dt>{m.lastCacheWrite}</dt>
                <dd>{formatTokens(usage.cacheWrite)}</dd>
              </>
            )}
          </dl>
        </div>
      ) : null}
    </span>
  );
}
