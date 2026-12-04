import { cleanup } from "@testing-library/react";
import { afterEach } from "vitest";

// jsdom 没有实现 <dialog> 的 showModal/show/close：用 open 属性与 close 事件模拟。
// 焦点约束、遮罩和 Esc 关闭的真实行为由 Playwright 冒烟覆盖。
if (typeof HTMLDialogElement.prototype.showModal !== "function") {
  HTMLDialogElement.prototype.showModal = function showModal(this: HTMLDialogElement) {
    this.setAttribute("open", "");
  };
  HTMLDialogElement.prototype.show = HTMLDialogElement.prototype.showModal;
  HTMLDialogElement.prototype.close = function close(this: HTMLDialogElement, returnValue?: string) {
    if (!this.hasAttribute("open")) return;
    this.removeAttribute("open");
    if (returnValue !== undefined) this.returnValue = returnValue;
    this.dispatchEvent(new Event("close"));
  };
}

// jsdom 没有实现 window.scrollTo：路由切换时的滚动恢复会调用它，未桩住会在每次导航后刷出“Not implemented”。
window.scrollTo = () => undefined;

// jsdom 没有实现 Element.scrollIntoView：翻页后滚到结果顶部、跳到某一张介质都会调用它。需要断言调用的测试自己换成 vi.fn()。
Element.prototype.scrollIntoView = () => undefined;

// jsdom 没有实现 Element.scrollTo：歌词面板把当前行滚到中部时会调用它。需要断言调用的测试自己换成 vi.fn()。
Element.prototype.scrollTo = () => undefined;

// jsdom 没有实现 window.matchMedia：歌词面板据此决定是否平滑滚动。默认是“没有偏好”；测试减少动态效果时自己覆盖。
window.matchMedia = (query: string): MediaQueryList => ({
  matches: false,
  media: query,
  onchange: null,
  addEventListener: () => undefined,
  removeEventListener: () => undefined,
  addListener: () => undefined,
  removeListener: () => undefined,
  dispatchEvent: () => false,
});

// 界面语言跟随浏览器：jsdom 的首选语言是 en-US，这里设成简体中文，现有用例按中文断言；测英文的用例自己用 applyLocale 切换。
Object.defineProperty(window.navigator, "languages", { value: ["zh-CN"], configurable: true });
Object.defineProperty(window.navigator, "language", { value: "zh-CN", configurable: true });

afterEach(() => {
  cleanup();
});
