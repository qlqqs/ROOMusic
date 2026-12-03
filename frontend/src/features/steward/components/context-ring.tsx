import { useEffect, useId, useRef, useState } from "react";
import { useTooltip } from "../../../shared/ui";
import { sumUsage, type Turn } from "../run/reduce";
import styles from "./context-ring.module.css";
import { DEFAULT_CONTEXT_WINDOW, formatTokens } from "./turn-usage";
import { RING_WARNING_RATIO, UsageRing } from "./usage-ring";

function percentOf(part: number, whole: number): number {
  return Math.round((part / whole) * 100);
}

/**
 * 输入区发送键左边的上下文圆环：当前对话最近一轮的上下文占用（最后一步的输入 / 模型的上下文长度，不知道时按管家的单次输入上限）。
 * 占用到 80% 起是警示色。点开是一小块说明：占用百分比与进度条、已用 / 总量、上一轮输入（缓存命中）与输出（推理）。
 * 没有回合或用量都未知时不显示。
 */
export function ContextRing({ turns, contextLength }: { turns: readonly Turn[]; contextLength: number | null }) {
  const [open, setOpen] = useState(false);
  const wrapper = useRef<HTMLSpanElement>(null);
  const panelId = useId();
  const usage = [...turns].reverse().map((turn) => sumUsage(turn.usage)).find((total) => total !== null && total.lastInput !== null) ?? null;
  const window = contextLength ?? DEFAULT_CONTEXT_WINDOW;
  const used = usage?.lastInput ?? null;
  const percent = used === null ? 0 : percentOf(used, window);
  const label = `上下文 ${percent}%${percent >= RING_WARNING_RATIO * 100 ? "，即将用满" : ""}`;
  const tip = useTooltip(open ? undefined : label);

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
      <button type="button" className={styles.button} aria-label={label} aria-expanded={open} aria-controls={open ? panelId : undefined} onClick={() => setOpen((value) => !value)} {...tip.triggerProps}>
        <UsageRing ratio={used / window} size={20} />
      </button>
      {tip.tooltip}
      {open ? (
        <div id={panelId} className={styles.panel} role="group" aria-label="上下文用量">
          <p className={styles.title}>
            <span>上下文</span>
            <span className={styles.number}>{percent}%</span>
          </p>
          <span className={styles.bar} data-high={percent >= RING_WARNING_RATIO * 100 ? "" : undefined} aria-hidden="true">
            <span style={{ width: `${Math.min(percent, 100)}%` }} />
          </span>
          <dl className={styles.rows}>
            <dt>已用</dt>
            <dd>{`${formatTokens(used)} / ${formatTokens(window)}`}</dd>
            {usage.input === null ? null : (
              <>
                <dt>上一轮输入</dt>
                <dd>{`${formatTokens(usage.input)}${usage.cached !== null && usage.input > 0 ? `（缓存命中 ${percentOf(usage.cached, usage.input)}%）` : ""}`}</dd>
              </>
            )}
            {usage.output === null ? null : (
              <>
                <dt>上一轮输出</dt>
                <dd>{`${formatTokens(usage.output)}${usage.reasoning !== null ? `（推理 ${formatTokens(usage.reasoning)}）` : ""}`}</dd>
              </>
            )}
          </dl>
        </div>
      ) : null}
    </span>
  );
}
