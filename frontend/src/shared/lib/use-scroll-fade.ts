import { useEffect, type RefObject } from "react";

/**
 * 横向滚动的一行：左边还能往回滑时标上 data-fade-start，右边还有内容时标上 data-fade-end，样式据此在那一端渐隐。
 * 滚动与尺寸变化时更新；不溢出时两个标记都不出现。
 */
export function useScrollFade(ref: RefObject<HTMLElement | null>): void {
  useEffect(() => {
    const element = ref.current;
    if (element === null) return;
    const update = () => {
      const max = element.scrollWidth - element.clientWidth;
      element.toggleAttribute("data-fade-start", element.scrollLeft > 1);
      element.toggleAttribute("data-fade-end", element.scrollLeft < max - 1);
    };
    update();
    element.addEventListener("scroll", update, { passive: true });
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(update);
    observer?.observe(element);
    return () => {
      element.removeEventListener("scroll", update);
      observer?.disconnect();
    };
  }, [ref]);
}
