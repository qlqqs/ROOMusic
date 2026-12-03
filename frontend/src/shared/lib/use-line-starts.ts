import { useLayoutEffect, type RefObject } from "react";

/**
 * 可换行的一组项（例如居中的概况行）：给每一行的第一项加 data-line-start，样式据此不在行首画分隔符。
 * 容器尺寸变化时重新比较各项的 offsetTop。标记只用来隐藏分隔符，不改变项的宽度，所以不会因此改变折行。
 */
export function useLineStarts(ref: RefObject<HTMLElement | null>, deps: readonly unknown[]): void {
  useLayoutEffect(() => {
    const container = ref.current;
    if (container === null) return;
    const mark = () => {
      let lastTop: number | null = null;
      for (const child of container.children) {
        if (!(child instanceof HTMLElement)) continue;
        const top = child.offsetTop;
        const start = lastTop === null || top > lastTop + 1;
        if (start) child.dataset["lineStart"] = "";
        else delete child.dataset["lineStart"];
        lastTop = top;
      }
    };
    mark();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(mark);
    observer.observe(container);
    return () => observer.disconnect();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- deps 由调用方给出：项变化时重新标记
  }, deps);
}
