import { afterEach, expect, it } from "vitest";
import { accessibleName } from "./dom-text";
import { pageSnapshot } from "./page-snapshot";

afterEach(() => document.body.replaceChildren());

it("读屏名屏蔽自身、子树与 aria-labelledby 引用的私人文字", () => {
  document.body.innerHTML = '<main>公开 <a href="/">进入 <span id="title" data-diagnostics-private aria-label="合成标题">合成标题</span></a></main><button aria-labelledby="title"></button>';
  const [main, link, title, button] = document.querySelectorAll("main, a, span, button");
  expect([main, link, title, button].map((node) => node && accessibleName(node))).toEqual(["公开 进入 [private]", "进入 [private]", "[private]", "[private]"]);
});

it("树、焦点名称和对话框标题都屏蔽私人文字，密码只标记填写状态", () => {
  document.body.innerHTML = `<div role="dialog"><h2>编辑 <span data-diagnostics-private>合成标题</span></h2></div>
    <div data-diagnostics-private><button>合成正文</button><h3>内部结构</h3></div>
    <input type="password"><input type="password" value="synthetic-password">`;
  document.querySelector("button")?.focus();
  const result = pageSnapshot();
  expect(result.focused).toEqual({ role: "button", name: "[private]" });
  expect(result.dialogs).toEqual([expect.objectContaining({ name: "编辑 [private]" })]);
  expect(result.tree).toEqual(expect.stringContaining("[private]"));
  expect(result.tree).toEqual(expect.stringContaining("input:password (empty)"));
  expect(result.tree).toEqual(expect.stringContaining("input:password (filled)"));
  expect(JSON.stringify(result)).not.toMatch(/合成标题|合成正文|内部结构|synthetic-password/);
});
