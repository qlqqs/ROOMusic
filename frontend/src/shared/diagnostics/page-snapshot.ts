// 现场检查的“页面”项：按可访问性树的写法列出可见的结构与文字，交互元素与标题带位置和尺寸；私人区域只写 [private]，密码框的值不读。

import { accessibleName } from "./dom-text";
import { clip, PRIVATE_SELECTOR, PRIVATE_TEXT, redactUrl } from "./redact";

const LIMIT = 128 * 1024;
const SKIP_TAGS = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "TEMPLATE", "SVG", "PATH", "META", "LINK"]);
const LANDMARKS: Record<string, string> = { HEADER: "banner", NAV: "navigation", MAIN: "main", ASIDE: "complementary", FOOTER: "contentinfo", FORM: "form", DIALOG: "dialog", TABLE: "table", UL: "list", OL: "list" };
const INTERACTIVE_TAGS = new Set(["BUTTON", "A", "INPUT", "SELECT", "TEXTAREA", "SUMMARY"]);

function box(element: Element): string {
  const rect = element.getBoundingClientRect();
  return `[${Math.round(rect.x)},${Math.round(rect.y)} ${Math.round(rect.width)}×${Math.round(rect.height)}]`;
}

function hidden(element: Element): boolean {
  if (element.hasAttribute("hidden") || element.getAttribute("aria-hidden") === "true") return true;
  const style = getComputedStyle(element);
  return style.display === "none" || style.visibility === "hidden" || style.opacity === "0";
}

function roleOf(element: Element): string | null {
  const explicit = element.getAttribute("role");
  if (explicit) return explicit;
  if (/^H[1-6]$/.test(element.tagName)) return `heading${element.tagName.slice(1)}`;
  if (element.tagName === "A" && element.hasAttribute("href")) return "link";
  if (element.tagName === "BUTTON" || element.tagName === "SUMMARY") return "button";
  if (element.tagName === "INPUT") return `input:${(element as HTMLInputElement).type}`;
  if (element.tagName === "SELECT") return "select";
  if (element.tagName === "TEXTAREA") return "textbox";
  if (element.tagName === "IMG") return "img";
  return LANDMARKS[element.tagName] ?? null;
}

function controlState(element: Element): string {
  const parts: string[] = [];
  if (element instanceof HTMLInputElement) {
    if (element.type === "checkbox" || element.type === "radio") parts.push(element.checked ? "checked" : "unchecked");
    else if (element.type !== "password" && element.value !== "") parts.push(`value=${JSON.stringify(clip(element.value, 200))}`);
    else if (element.type === "password") parts.push(element.value === "" ? "empty" : "filled");
  }
  if (element instanceof HTMLSelectElement) parts.push(`value=${JSON.stringify(clip(element.selectedOptions[0]?.textContent?.trim() ?? "", 200))}`);
  if (element instanceof HTMLTextAreaElement && element.value !== "") parts.push(`chars=${element.value.length}`);
  for (const attribute of ["aria-expanded", "aria-checked", "aria-pressed", "aria-selected", "aria-current", "aria-busy", "aria-invalid"]) {
    const value = element.getAttribute(attribute);
    if (value !== null) parts.push(`${attribute.slice(5)}=${value}`);
  }
  if (element.hasAttribute("disabled") || element.getAttribute("aria-disabled") === "true") parts.push("disabled");
  if (element === document.activeElement) parts.push("focused");
  return parts.length === 0 ? "" : ` (${parts.join(", ")})`;
}

export function pageSnapshot(): Record<string, unknown> {
  const lines: string[] = [];
  let size = 0;
  let truncated = false;
  const push = (depth: number, text: string) => {
    if (truncated) return;
    const line = `${"  ".repeat(Math.min(depth, 30))}${text}`;
    size += line.length + 1;
    if (size > LIMIT) {
      truncated = true;
      return;
    }
    lines.push(line);
  };
  const walk = (node: Node, depth: number) => {
    if (truncated) return;
    if (node.nodeType === Node.TEXT_NODE) {
      const text = (node.textContent ?? "").replace(/\s+/g, " ").trim();
      if (text) push(depth, JSON.stringify(clip(text, 500)));
      return;
    }
    if (!(node instanceof Element) || SKIP_TAGS.has(node.tagName.toUpperCase())) return;
    if (hidden(node)) return;
    if (node.matches(PRIVATE_SELECTOR)) {
      push(depth, `${PRIVATE_TEXT} ${box(node)}`);
      return;
    }
    const role = roleOf(node);
    let childDepth = depth;
    if (role !== null) {
      const name = node.tagName === "IMG" ? (node as HTMLImageElement).alt : INTERACTIVE_TAGS.has(node.tagName) || node.hasAttribute("role") || role.startsWith("heading") ? accessibleName(node) : (node.getAttribute("aria-label") ?? "");
      const extra = node instanceof HTMLAnchorElement ? ` href=${redactUrl(node.href)}` : node instanceof HTMLImageElement ? ` src=${redactUrl(node.currentSrc || node.src)} loaded=${node.complete && node.naturalWidth > 0}` : "";
      push(depth, `- ${role}${name ? ` ${JSON.stringify(name)}` : ""}${controlState(node)}${extra} ${box(node)}`);
      childDepth = depth + 1;
      // 交互元素的文字已经是它的名字，不再逐段列出。
      if (INTERACTIVE_TAGS.has(node.tagName) || role === "button" || role === "link" || role.startsWith("heading")) return;
    }
    for (const child of node.childNodes) walk(child, childDepth);
  };
  walk(document.body, 0);
  const dialogs = [...document.querySelectorAll('[role="dialog"],[role="alertdialog"],dialog[open]')].filter((element) => !hidden(element)).map((element) => ({ name: accessibleName(element.querySelector("h1,h2,h3") ?? element), box: box(element) }));
  const active = document.activeElement;
  return {
    title: document.title,
    url: redactUrl(location.href),
    viewport: { width: innerWidth, height: innerHeight, scroll_x: scrollX, scroll_y: scrollY },
    focused: active === null || active === document.body ? null : { role: roleOf(active) ?? active.tagName.toLowerCase(), name: accessibleName(active) },
    dialogs,
    tree: lines.join("\n"),
    truncated,
  };
}
