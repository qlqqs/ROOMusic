import { fireEvent, renderHook } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { useScrollFade } from "./use-scroll-fade";

function setWidths(element: HTMLElement, scrollWidth: number, clientWidth: number) {
  Object.defineProperties(element, {
    scrollWidth: { configurable: true, value: scrollWidth },
    clientWidth: { configurable: true, value: clientWidth },
  });
}

it("有溢出时按滚动位置标记渐隐端，忽略边缘的 1 像素", () => {
  const element = document.createElement("ol");
  setWidths(element, 600, 300);
  const ref = { current: element };
  const { unmount } = renderHook(() => useScrollFade(ref));
  expect(element.hasAttribute("data-fade-start")).toBe(false);
  expect(element.hasAttribute("data-fade-end")).toBe(true);

  element.scrollLeft = 1;
  fireEvent.scroll(element);
  expect(element.hasAttribute("data-fade-start")).toBe(false);
  expect(element.hasAttribute("data-fade-end")).toBe(true);

  element.scrollLeft = 150;
  fireEvent.scroll(element);
  expect(element.hasAttribute("data-fade-start")).toBe(true);
  expect(element.hasAttribute("data-fade-end")).toBe(true);

  element.scrollLeft = 299;
  fireEvent.scroll(element);
  expect(element.hasAttribute("data-fade-start")).toBe(true);
  expect(element.hasAttribute("data-fade-end")).toBe(false);

  unmount();
  element.scrollLeft = 0;
  fireEvent.scroll(element);
  expect(element.hasAttribute("data-fade-end")).toBe(false);
});

it("尺寸变化后更新渐隐标记，内容放得下时清除两端标记", () => {
  const resize = vi.fn();
  const observe = vi.fn();
  const disconnect = vi.fn();
  vi.stubGlobal("ResizeObserver", class {
    constructor(notify: () => void) {
      resize.mockImplementation(notify);
    }
    observe = observe;
    disconnect = disconnect;
  });

  const element = document.createElement("ol");
  setWidths(element, 600, 600);
  const ref = { current: element };
  const { unmount } = renderHook(() => useScrollFade(ref));
  expect(element.hasAttribute("data-fade-start")).toBe(false);
  expect(element.hasAttribute("data-fade-end")).toBe(false);
  expect(observe).toHaveBeenCalledWith(element);

  setWidths(element, 600, 300);
  element.scrollLeft = 150;
  resize();
  expect(element.hasAttribute("data-fade-start")).toBe(true);
  expect(element.hasAttribute("data-fade-end")).toBe(true);

  setWidths(element, 600, 600);
  element.scrollLeft = 0;
  resize();
  expect(element.hasAttribute("data-fade-start")).toBe(false);
  expect(element.hasAttribute("data-fade-end")).toBe(false);

  unmount();
  expect(disconnect).toHaveBeenCalledOnce();
});
