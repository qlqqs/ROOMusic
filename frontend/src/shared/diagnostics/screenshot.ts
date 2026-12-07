// 现场检查的截图：在浏览器里把当前视口画成 JPEG（modern-screenshot，按需加载，不进首屏包），不弹系统权限框。
// 私人区域在克隆出来的节点上盖成灰块，页面本身不变。

import { PRIVATE_SELECTOR } from "./redact";

const MAX_EDGE = 2560;
const MAX_BYTES = 2 * 1024 * 1024;

function maskPrivate(root: Node): void {
  if (!(root instanceof Element)) return;
  const targets = root.matches(PRIVATE_SELECTOR) ? [root] : [...root.querySelectorAll(PRIVATE_SELECTOR)];
  for (const target of targets) {
    if (!(target instanceof HTMLElement)) continue;
    target.style.setProperty("background", "#8a8a8a", "important");
    // 截图库会把计算后的 -webkit-text-fill-color 写到克隆节点上，只改 color 遮不住直接放在元素里的文字。
    for (const property of ["color", "-webkit-text-fill-color", "text-shadow"]) target.style.setProperty(property, property === "text-shadow" ? "none" : "transparent", "important");
    if (target instanceof HTMLTextAreaElement || target instanceof HTMLInputElement) {
      target.value = "";
      target.textContent = "";
      target.placeholder = "";
    }
    for (const child of target.querySelectorAll<HTMLElement>("*")) child.style.setProperty("visibility", "hidden", "important");
  }
}

function dataUrlToBlob(dataUrl: string): Blob {
  const [header, base64 = ""] = dataUrl.split(",");
  const type = /data:([^;]+)/.exec(header ?? "")?.[1] ?? "image/jpeg";
  const binary = atob(base64);
  const bytes = new Uint8Array(binary.length);
  for (let index = 0; index < binary.length; index += 1) bytes[index] = binary.charCodeAt(index);
  return new Blob([bytes], { type });
}

export async function captureViewport(): Promise<{ blob: Blob; width: number; height: number }> {
  const { domToJpeg } = await import("modern-screenshot");
  const width = innerWidth;
  const height = innerHeight;
  const scale = Math.min(devicePixelRatio || 1, MAX_EDGE / Math.max(width, height));
  let quality = 0.82;
  for (;;) {
    const dataUrl = await domToJpeg(document.body, {
      width,
      height,
      scale,
      quality,
      backgroundColor: getComputedStyle(document.body).backgroundColor || "#ffffff",
      timeout: 8_000,
      onCloneNode: maskPrivate,
    });
    const blob = dataUrlToBlob(dataUrl);
    if (blob.size <= MAX_BYTES || quality <= 0.4) return { blob, width: Math.round(width * scale), height: Math.round(height * scale) };
    quality -= 0.15;
  }
}
