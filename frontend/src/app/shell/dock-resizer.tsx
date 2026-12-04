import { useRef, type KeyboardEvent, type PointerEvent } from "react";
import { DOCK_WIDTH_DEFAULT, DOCK_WIDTH_MAX, DOCK_WIDTH_MIN, setDockWidth } from "../../features/steward";
import styles from "./app-shell.module.css";
import { useMessages } from "../../shared/i18n";
import { shellMessages } from "./messages";

/** 方向键每次改多少（px）。 */
const STEP = 10;

/**
 * 管家卡片左边缘的拖宽把手：指针向左拖变宽、向右拖变窄；聚焦后方向键每次 10px，Home、End 到最窄、最宽。
 * 宽度夹在 360–560px，记在这个浏览器里；窗口放不下时样式按现有规则收窄（这里不管）。
 */
export function DockResizer({ width }: { width: number | null }) {
  const m = useMessages(shellMessages);
  const drag = useRef<{ x: number; width: number } | null>(null);
  const current = width ?? DOCK_WIDTH_DEFAULT;

  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    const dock = event.currentTarget.parentElement;
    drag.current = { x: event.clientX, width: dock?.getBoundingClientRect().width ?? current };
    event.currentTarget.setPointerCapture(event.pointerId);
    document.body.dataset.resizing = "";
    event.preventDefault();
  };
  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    const start = drag.current;
    if (start === null) return;
    setDockWidth(start.width + (start.x - event.clientX));
  };
  const end = (event: PointerEvent<HTMLDivElement>) => {
    if (drag.current === null) return;
    drag.current = null;
    if (event.currentTarget.hasPointerCapture(event.pointerId)) event.currentTarget.releasePointerCapture(event.pointerId);
    delete document.body.dataset.resizing;
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const next =
      event.key === "ArrowLeft" ? current + STEP : event.key === "ArrowRight" ? current - STEP : event.key === "Home" ? DOCK_WIDTH_MIN : event.key === "End" ? DOCK_WIDTH_MAX : null;
    if (next === null) return;
    event.preventDefault();
    setDockWidth(next);
  };

  return (
    <div
      className={styles.dockResizer}
      role="separator"
      aria-orientation="vertical"
      aria-label={m.resizeDock}
      aria-valuemin={DOCK_WIDTH_MIN}
      aria-valuemax={DOCK_WIDTH_MAX}
      aria-valuenow={current}
      tabIndex={0}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={end}
      onPointerCancel={end}
      onKeyDown={onKeyDown}
    />
  );
}
