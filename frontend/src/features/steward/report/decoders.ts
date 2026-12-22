import { decode as d } from "../../../shared/api";

const issueDecoder = d.object({
  number: d.integer({ min: 1 }),
  title: d.string(),
  state: d.oneOf(["open", "closed"] as const),
  url: d.string({ min: 1 }),
});

const lines = () => d.optional(d.array(d.string(), { max: 12 }));

export const reportFixKinds = ["in_app", "on_server"] as const;
export const reportStates = ["investigating", "ready", "closed"] as const;
export const reportVerdicts = ["bug", "environment", "undetermined"] as const;

/** 环境问题的处理办法：程序内的设置（改哪些设置）或服务器上的步骤（可带命令）。 */
const fixDecoder = d.object({
  kind: d.oneOf(reportFixKinds),
  tools: lines(),
  changes: lines(),
  steps: lines(),
  commands: lines(),
});

/** 报告正文：各栏对应 GitHub 问题模板；bug 报告已按公开标准脱敏。 */
const bodyDecoder = d.object({
  title: d.string(),
  version: d.string(),
  what_happened: d.string(),
  steps: d.string(),
  request_id: d.string(),
  diagnostics: d.string(),
  environment: d.string(),
  duplicates: d.array(issueDecoder, { max: 10 }),
  fix: d.optional(fixDecoder),
});

/** 问题报告：file_issue_report 的结果、报告接口与待处理条目里是同一个资源。调查中 verdict 与 report 为 null。 */
export const reportDecoder = d.object({
  id: d.uuid(),
  conversation_id: d.nullable(d.uuid()),
  origin: d.oneOf(["chat", "background"] as const),
  state: d.oneOf(reportStates),
  verdict: d.nullable(d.oneOf(reportVerdicts)),
  app_version: d.string(),
  created_at: d.timestamp(),
  closed_at: d.nullable(d.timestamp()),
  opened_on_github_at: d.nullable(d.timestamp()),
  rechecked_at: d.optional(d.nullable(d.timestamp())),
  report: d.nullable(bodyDecoder),
});

export const decodeReport = d.defineDecoder(reportDecoder);
export type ReportDTO = d.Infer<typeof reportDecoder>;
export type ReportBodyDTO = d.Infer<typeof bodyDecoder>;
export type ReportIssueDTO = d.Infer<typeof issueDecoder>;
export type ReportVerdict = NonNullable<ReportDTO["verdict"]>;

/** 工具结果里的报告；形状不对时为 null（过程里那一行照常显示）。 */
export function reportOf(output: unknown): ReportDTO | null {
  try {
    return decodeReport(output);
  } catch {
    return null;
  }
}
