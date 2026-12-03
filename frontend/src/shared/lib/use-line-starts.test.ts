import { renderHook } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { useLineStarts } from "./use-line-starts";

function lineItem(top: number) {
  const item = document.createElement("li");
  setTop(item, top);
  return item;
}

function setTop(item: HTMLElement, top: number) {
  Object.defineProperty(item, "offsetTop", { configurable: true, value: top });
}

function lineStarts(list: HTMLUListElement) {
  return Array.from(list.querySelectorAll("li[data-line-start]"));
}

it("标出每行第一项，容器尺寸变化后清除旧标记", () => {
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

  const list = document.createElement("ul");
  const first = lineItem(0);
  const second = lineItem(1);
  const third = lineItem(24);
  list.append(first, second, third);
  const ref = { current: list };
  const { unmount } = renderHook(() => useLineStarts(ref, []));
  expect(lineStarts(list)).toEqual([first, third]);
  expect(observe).toHaveBeenCalledWith(list);

  setTop(second, 24);
  resize();
  expect(lineStarts(list)).toEqual([first, second]);

  unmount();
  expect(disconnect).toHaveBeenCalledOnce();
});

it("内容变化后重新标记换行的项", () => {
  const list = document.createElement("ul");
  const first = lineItem(0);
  const second = lineItem(0);
  list.append(first, second);
  const ref = { current: list };
  const { rerender } = renderHook(({ count }) => useLineStarts(ref, [count]), {
    initialProps: { count: 2 },
  });
  expect(lineStarts(list)).toEqual([first]);

  const newFirst = lineItem(0);
  list.prepend(newFirst);
  setTop(second, 24);
  rerender({ count: 3 });
  expect(lineStarts(list)).toEqual([newFirst, second]);
});
