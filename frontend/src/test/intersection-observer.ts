import { vi } from "vitest";

/**
 * jsdom 没有 IntersectionObserver：装一个由测试驱动的替身。observed 列出正在观察的元素，
 * intersect 让观察某个元素的回调收到“进入视野”。用完由调用方 vi.unstubAllGlobals()。
 */
export function installIntersectionObserver() {
  const observers = new Set<FakeIntersectionObserver>();
  class FakeIntersectionObserver {
    readonly root = null;
    readonly rootMargin = "0px";
    readonly thresholds = [0];
    readonly targets = new Set<Element>();
    constructor(readonly callback: IntersectionObserverCallback) {
      observers.add(this);
    }
    observe(target: Element) {
      this.targets.add(target);
    }
    unobserve(target: Element) {
      this.targets.delete(target);
    }
    disconnect() {
      this.targets.clear();
      observers.delete(this);
    }
    takeRecords(): IntersectionObserverEntry[] {
      return [];
    }
  }
  vi.stubGlobal("IntersectionObserver", FakeIntersectionObserver);
  return {
    observed: () => [...observers].flatMap((observer) => [...observer.targets]),
    intersect(target: Element) {
      for (const observer of [...observers]) {
        if (!observer.targets.has(target)) continue;
        const rect = target.getBoundingClientRect();
        const entry: IntersectionObserverEntry = { target, isIntersecting: true, intersectionRatio: 1, boundingClientRect: rect, intersectionRect: rect, rootBounds: null, time: 0 };
        observer.callback([entry], observer as unknown as IntersectionObserver);
      }
    },
  };
}
