import { describe, expect, it } from "vitest";
import type { ReportBodyDTO } from "./decoders";
import { GENERATED_NOTE, issueLink, issueText, MAX_ISSUE_URL_LENGTH, PROJECT_REPOSITORY } from "./issue-link";

const body: ReportBodyDTO = {
  title: "扫描收尾超时后，扫描记录一直显示“进行中”",
  version: "0.8.19 (c4e1a9b)",
  what_happened: "扫描进度停在 99%，结束扫描等写锁 30 秒后失败。",
  steps: "1. 开启自动整理\n2. 同时开始一次完整扫描",
  request_id: "req_7f3c91a0e2",
  diagnostics: "version: 0.8.19\nmigration_version: 164",
  environment: "Docker Compose（host 网络）",
  duplicates: [],
};

function paramsOf(url: string): URLSearchParams {
  const parsed = new URL(url);
  expect(`${parsed.origin}${parsed.pathname}`).toBe(`${PROJECT_REPOSITORY}/issues/new`);
  return parsed.searchParams;
}

describe("预填链接", () => {
  it("按 bug_report.yml 的字段 id 逐栏填写，使用环境末尾带生成说明", () => {
    const link = issueLink(body);
    expect(link.truncated).toBe(false);
    const params = paramsOf(link.url);
    expect(Object.fromEntries(params)).toEqual({
      template: "bug_report.yml",
      title: body.title,
      version: body.version,
      "what-happened": body.what_happened,
      steps: body.steps,
      "request-id": body.request_id,
      diagnostics: body.diagnostics,
      environment: `${body.environment}\n\n${GENERATED_NOTE}`,
    });
  });

  it("空栏不出现在链接里；使用环境为空时只有生成说明", () => {
    const params = paramsOf(issueLink({ ...body, steps: "", request_id: " ", environment: "" }).url);
    expect(params.has("steps")).toBe(false);
    expect(params.has("request-id")).toBe(false);
    expect(params.get("environment")).toBe(GENERATED_NOTE);
  });

  it("超长时先截短诊断信息，链接不超过上限，其余栏保持原样", () => {
    const diagnostics = Array.from({ length: 400 }, (_, index) => `${index} ERROR 扫描收尾失败 module=library event=scan.finalize`).join("\n");
    const link = issueLink({ ...body, diagnostics });
    expect(link.truncated).toBe(true);
    expect(link.url.length).toBeLessThanOrEqual(MAX_ISSUE_URL_LENGTH);
    const params = paramsOf(link.url);
    expect(params.get("what-happened")).toBe(body.what_happened);
    expect(params.get("steps")).toBe(body.steps);
    const shortened = params.get("diagnostics") ?? "";
    expect(diagnostics.startsWith(shortened.slice(0, shortened.indexOf("\n…")))).toBe(true);
    expect(shortened).toContain("已截短");
  });

  it("诊断信息截完还超长时，依次截短复现步骤与发生了什么", () => {
    const long = "很长的描述。".repeat(1500);
    const link = issueLink({ ...body, diagnostics: "x", steps: long, what_happened: long });
    expect(link.truncated).toBe(true);
    expect(link.url.length).toBeLessThanOrEqual(MAX_ISSUE_URL_LENGTH);
    const params = paramsOf(link.url);
    expect(params.get("title")).toBe(body.title);
    expect(params.get("version")).toBe(body.version);
  });
});

describe("复制的完整内容", () => {
  it("标题在前，各栏带模板标签，诊断信息放进代码块，空栏省略", () => {
    const text = issueText({ ...body, request_id: "" });
    expect(text.startsWith(`${body.title}\n\n### 版本 / Version\n\n${body.version}`)).toBe(true);
    expect(text).toContain("### 诊断信息 / Diagnostics\n\n```\nversion: 0.8.19\nmigration_version: 164\n```");
    expect(text).not.toContain("错误编号");
    expect(text.endsWith(GENERATED_NOTE)).toBe(true);
  });
});
