import { expect, it } from "vitest";
import { redactBodyText, redactJson, redactUrl, safeJson } from "./redact";

it("本站网址保留普通查询，外站网址去掉认证信息", () => {
  expect(decodeURIComponent(redactUrl("/library?token=synthetic&sort=title#section"))).toBe("/library?token=[redacted]&sort=title");
  expect(decodeURIComponent(redactUrl("https://demo:sample@static.example.test/file?api_key=sample&id=7"))).toBe("https://static.example.test/file?api_key=[redacted]&id=7");
});

it("嵌套 JSON 与 JSON 正文屏蔽非空凭据，保留空值和普通键", () => {
  const input = [{ Password: "synthetic", token: null, api_key: "", sort_key: "title" }];
  const expected = [{ Password: "[redacted]", token: null, api_key: "", sort_key: "title" }];
  expect(redactJson(input)).toEqual(expected);
  expect(redactBodyText(JSON.stringify(input), 512)).toEqual({ text: JSON.stringify(expected), truncated: false });
  expect(redactBodyText("<html>synthetic</html>", 6)).toEqual({ text: "<html>", truncated: true });
});

it("序列化控制台值时处理循环、集合和长度上限", () => {
  const value: Record<string, unknown> = { ids: new Set([1n]), pairs: new Map([["count", 2]]) };
  value.self = value;
  expect(JSON.parse(safeJson(value, 256))).toEqual({ ids: ["1"], pairs: { count: 2 }, self: "[circular]" });
  expect(safeJson("0123456789", 5)).toBe('"0123…[truncated]');
});
