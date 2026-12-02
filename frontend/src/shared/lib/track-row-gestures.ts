import type { MouseEvent } from "react";

// 曲目行的鼠标手势（专辑曲目表与“我的音乐”曲目表共用）：双击一行等同于点它的播放按钮（带 data-track-play 的按钮）。

/** 双击发生在这些元素上时不播放：它们有自己的点击含义。 */
const INTERACTIVE = "a, button, input, select, textarea, label, summary, [role='menuitem']";

export function isInteractive(target: EventTarget): boolean {
  return target instanceof Element && target.closest(INTERACTIVE) !== null;
}

/** 双击的第二次按下不选中文字（否则双击会选中一个词）；按在控件上时不拦，焦点照常移动。 */
export function preventWordSelection(event: MouseEvent<HTMLElement>) {
  if (event.detail > 1 && !isInteractive(event.target)) event.preventDefault();
}

/**
 * 双击行：等同于点这一行的播放按钮（按钮不可用时什么也不做）。在链接、按钮上双击不触发；
 * 拖选了文字（选区不是空的）时不触发，免得选文字时误播。
 */
export function playOnDoubleClick(event: MouseEvent<HTMLElement>) {
  if (isInteractive(event.target)) return;
  const selection = window.getSelection();
  if (selection !== null && !selection.isCollapsed) return;
  const play = event.currentTarget.querySelector<HTMLButtonElement>("button[data-track-play]");
  if (play === null || play.disabled) return;
  play.click();
}
