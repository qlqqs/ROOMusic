// 页面元素的文字与读屏名：采集点击、页面快照共用。私人区域（PRIVATE_SELECTOR）整块写成 [private]。

import { clip, PRIVATE_SELECTOR, PRIVATE_TEXT } from "./redact";

export function isPrivate(node: Element | null): boolean {
  return node?.closest(PRIVATE_SELECTOR) != null;
}

/** 元素内的文字，空白合并；其中的私人区域整块写成 [private]。 */
export function visibleText(element: Element): string {
  if (isPrivate(element)) return PRIVATE_TEXT;
  let source = element;
  if (element.querySelector(PRIVATE_SELECTOR) !== null) {
    source = element.cloneNode(true) as Element;
    source.querySelectorAll(PRIVATE_SELECTOR).forEach((node) => {
      node.textContent = ` ${PRIVATE_TEXT} `;
    });
  }
  return (source.textContent ?? "").replace(/\s+/g, " ").trim();
}

/** 元素的读屏名：aria-label、aria-labelledby、title、可见文字；私人区域内只写 [private]。 */
export function accessibleName(element: Element): string {
  if (isPrivate(element)) return PRIVATE_TEXT;
  const label = element.getAttribute("aria-label");
  if (label) return clip(label.trim(), 120);
  const labelledBy = element.getAttribute("aria-labelledby");
  if (labelledBy) {
    const text = labelledBy
      .split(/\s+/)
      .map((id) => {
        const target = document.getElementById(id);
        return target === null ? "" : visibleText(target);
      })
      .filter(Boolean)
      .join(" ");
    if (text) return clip(text, 120);
  }
  if (element instanceof HTMLInputElement && element.type !== "password") {
    const id = element.id;
    const labelElement = id ? document.querySelector(`label[for="${CSS.escape(id)}"]`) : null;
    const labelText = labelElement === null ? undefined : visibleText(labelElement);
    if (labelText) return clip(labelText, 120);
    if (element.placeholder) return clip(element.placeholder, 120);
  }
  const title = element.getAttribute("title");
  const text = visibleText(element);
  if (text) return clip(text, 120);
  if (title) return clip(title, 120);
  if (element instanceof HTMLImageElement) return clip(element.alt, 120);
  return "";
}
