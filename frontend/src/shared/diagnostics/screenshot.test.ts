import { afterEach, expect, it, vi } from "vitest";
import type { Options } from "modern-screenshot";
import { captureViewport } from "./screenshot";

const { render } = vi.hoisted(() => ({ render: vi.fn<(node: Node, options: Options) => Promise<string>>() }));
vi.mock("modern-screenshot", () => ({ domToJpeg: render }));
afterEach(() => document.body.replaceChildren());

it("截图克隆上的私人区域盖灰块、隐藏文字与子元素，并清空表单", async () => {
  document.body.innerHTML = `<article data-diagnostics-private>合成正文<span>子标题</span></article>
    <textarea data-diagnostics-private placeholder="草稿">合成输入</textarea>
    <input data-diagnostics-private placeholder="提示" value="合成值"><p>公开</p>`;
  const clone = document.body.cloneNode(true) as HTMLElement;
  render.mockImplementationOnce(async (_root, options) => {
    if (!options?.onCloneNode) throw new Error("缺少克隆回调");
    await options.onCloneNode(clone);
    return "data:image/jpeg;base64,/9j/";
  });
  await captureViewport();
  for (const element of clone.querySelectorAll<HTMLElement>("[data-diagnostics-private]")) {
    expect(element.style.backgroundColor).toBe("rgb(138, 138, 138)");
    expect(element.style.color).toBe("transparent");
    expect(element.style.getPropertyValue("-webkit-text-fill-color")).toBe("transparent");
  }
  expect(clone.querySelector("span")?.style.visibility).toBe("hidden");
  for (const input of clone.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>("textarea,input")) {
    expect([input.value, input.placeholder]).toEqual(["", ""]);
  }
  expect(clone.querySelector("p")?.hasAttribute("style")).toBe(false);
  expect(document.querySelector("textarea")?.value).toBe("合成输入");
  expect(document.querySelector("article")?.hasAttribute("style")).toBe(false);
});
