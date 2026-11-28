import { useEffect, useLayoutEffect, useRef } from "react";

/** 焦点在可输入的控件里、或有模态对话框打开时，不响应单键快捷键。 */
function typingOrModal(target: EventTarget | null): boolean {
  if (document.querySelector("dialog[open]") !== null) return true;
  if (!(target instanceof HTMLElement)) return false;
  return target.isContentEditable || target.closest("input, textarea, select") !== null;
}

/**
 * 队列的 J / K：J 选下一项，K 选上一项（没有选中时 J 选第一项）。按住修饰键时不响应。onSelect 由调用方写进地址。
 */
export function useQueueKeys(keys: readonly string[], selected: string | undefined, onSelect: (key: string) => void): void {
  const latest = useRef({ keys, selected, onSelect });
  useLayoutEffect(() => {
    latest.current = { keys, selected, onSelect };
  });
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "j" && event.key !== "k") return;
      if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey || typingOrModal(event.target)) return;
      const { keys: list, selected: current, onSelect: select } = latest.current;
      if (list.length === 0) return;
      const index = current === undefined ? -1 : list.indexOf(current);
      const next = event.key === "j" ? Math.min(list.length - 1, index + 1) : Math.max(0, index - 1);
      const target = list[next];
      if (target === undefined || target === current) return;
      event.preventDefault();
      select(target);
    };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, []);
}

/** 当前项之后第一个没有处理完的项；都处理完时为 undefined。“下一项”按钮用它。 */
export function nextPending<T>(entries: readonly { item: T; done: boolean }[], keyOf: (item: T) => string, current: string | undefined): string | undefined {
  const index = entries.findIndex((entry) => keyOf(entry.item) === current);
  for (let step = 1; step <= entries.length; step += 1) {
    const entry = entries[(index + step + entries.length) % entries.length];
    if (entry !== undefined && !entry.done && keyOf(entry.item) !== current) return keyOf(entry.item);
  }
  return undefined;
}
