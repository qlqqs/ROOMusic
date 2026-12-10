import { useNavigate } from "@tanstack/react-router";
import { Bug, Check, ChevronRight, CircleCheck, CircleDot, CircleHelp, Copy, ExternalLink, Globe, RefreshCw, Search, Server, SquareArrowOutUpRight, TriangleAlert, Wrench, X } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, useMutationToast, useTooltip } from "../../../shared/ui";
import { useMessages } from "../../../shared/i18n";
import { saveDraft } from "../dock-store";
import { stewardMessages } from "../messages";
import type { ReportBodyDTO, ReportDTO, ReportIssueDTO, ReportVerdict } from "./decoders";
import { issueLink, issueText } from "./issue-link";
import { useReport } from "./use-report";
import styles from "./report-card.module.css";

const verdictIcons: Readonly<Record<ReportVerdict, typeof Bug>> = { bug: Bug, environment: Wrench, undetermined: CircleHelp };

/** 结论的图标：程序问题是虫子，环境问题按处理位置分扳手（程序内）与服务器，查不出是问号。 */
export function ReportIcon({ report, size = 16 }: { report: ReportDTO; size?: number }) {
  const Icon = report.verdict === "environment" && report.report?.fix?.kind === "on_server" ? Server : verdictIcons[report.verdict ?? "undetermined"];
  return <Icon size={size} aria-hidden="true" />;
}

function canClipboard(): boolean {
  return typeof navigator !== "undefined" && navigator.clipboard !== undefined && window.isSecureContext;
}

/** 复制按钮：复制后两秒内显示对勾。 */
function CopyButton({ text, label, size = "md" }: { text: string; label: string; size?: "sm" | "md" }) {
  const m = useMessages(stewardMessages);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 2_000);
    return () => window.clearTimeout(timer);
  }, [copied]);
  if (!canClipboard()) return null;
  return (
    <Button
      variant="icon"
      size={size}
      icon={copied ? <Check size={size === "sm" ? 14 : 16} /> : <Copy size={size === "sm" ? 14 : 16} />}
      label={copied ? m.rpCopied : label}
      onClick={() => void navigator.clipboard.writeText(text).then(() => setCopied(true))}
    />
  );
}

/** “将公开”：悬停说明提交后公开可见。 */
function PublicMark() {
  const m = useMessages(stewardMessages);
  const tip = useTooltip(m.rpPublicTip);
  return (
    <>
      <span className={styles.public} tabIndex={0} {...tip.triggerProps}>
        <Globe size={14} aria-hidden="true" />
        {m.rpPublic}
      </span>
      {tip.tooltip}
    </>
  );
}

function Diagnostics({ text }: { text: string }) {
  const m = useMessages(stewardMessages);
  return (
    <details className={styles.diagnostics}>
      <summary>
        <ChevronRight size={14} aria-hidden="true" />
        {m.rpShowDiagnostics}
      </summary>
      <pre>{text}</pre>
    </details>
  );
}

/** 报告各栏：程序问题按 GitHub 模板逐栏列出（空栏不显示）；其余结论只有经过与证据。 */
function Fields({ body, verdict }: { body: ReportBodyDTO; verdict: ReportVerdict }) {
  const m = useMessages(stewardMessages);
  const rows: { key: string; label: string; value: ReactNode }[] = [{ key: "what", label: m.rpWhatHappened, value: <p className={styles.text}>{body.what_happened}</p> }];
  if (verdict === "bug") {
    if (body.steps.trim() !== "") rows.push({ key: "steps", label: m.rpSteps, value: <p className={styles.text}>{body.steps}</p> });
    if (body.request_id.trim() !== "") rows.push({ key: "request", label: m.rpRequestId, value: <code className={styles.mono}>{body.request_id}</code> });
    rows.push({ key: "version", label: m.rpVersion, value: <code className={styles.mono}>{body.version}</code> });
    if (body.diagnostics.trim() !== "") rows.push({ key: "diagnostics", label: m.rpDiagnostics, value: <Diagnostics text={body.diagnostics} /> });
    if (body.environment.trim() !== "") rows.push({ key: "environment", label: m.rpEnvironment, value: <p className={styles.text}>{body.environment}</p> });
  }
  return (
    <dl className={styles.fields}>
      {rows.map((row) => (
        <div key={row.key} className={styles.field}>
          <dt>{row.label}</dt>
          <dd>{row.value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Duplicates({ issues }: { issues: readonly ReportIssueDTO[] }) {
  const m = useMessages(stewardMessages);
  if (issues.length === 0) return null;
  return (
    <section className={styles.duplicates} aria-label={m.rpDuplicates}>
      <h4>{m.rpDuplicates}</h4>
      <ul>
        {issues.map((issue) => (
          <li key={issue.number}>
            <a className={styles.duplicate} href={issue.url} target="_blank" rel="noreferrer noopener">
              {issue.state === "open" ? (
                <CircleDot className={styles.issueOpen} size={14} role="img" aria-label={m.rpIssueOpen} />
              ) : (
                <CircleCheck className={styles.issueClosed} size={14} role="img" aria-label={m.rpIssueClosed} />
              )}
              <span className={styles.number}>#{issue.number}</span>
              <span className={styles.issueTitle}>{issue.title}</span>
              <ExternalLink className={styles.external} size={14} aria-hidden="true" />
            </a>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** “设置名称：现值 → 新值”拆成三段；不是这个写法的整行照写。 */
export function changeOf(line: string): { name: string; from: string; to: string } | null {
  const colon = line.search(/[：:]/);
  if (colon <= 0) return null;
  const rest = line.slice(colon + 1);
  const arrow = rest.indexOf("→");
  if (arrow < 0) return null;
  const from = rest.slice(0, arrow).trim();
  const to = rest.slice(arrow + 1).trim();
  return to === "" ? null : { name: line.slice(0, colon).trim(), from, to };
}

function Fix({ fix }: { fix: NonNullable<ReportBodyDTO["fix"]> }) {
  const m = useMessages(stewardMessages);
  if (fix.kind === "in_app") {
    return (
      <section className={styles.fix} aria-label={m.rpFixInApp}>
        <h4>
          <Wrench size={14} aria-hidden="true" />
          {m.rpFixInApp}
        </h4>
        <ul className={styles.changes}>
          {(fix.changes ?? []).map((line, index) => {
            const change = changeOf(line);
            return (
              <li key={index}>
                {change === null ? (
                  line
                ) : (
                  <>
                    <span className={styles.changeName}>{change.name}</span>
                    <span className={styles.changeValues}>
                      {change.from === "" ? null : (
                        <>
                          <del className={styles.old}>{change.from}</del>
                          <span className={styles.arrow} aria-hidden="true">
                            →
                          </span>
                        </>
                      )}
                      <ins className={styles.new}>{change.to}</ins>
                    </span>
                  </>
                )}
              </li>
            );
          })}
        </ul>
      </section>
    );
  }
  const commands = fix.commands ?? [];
  return (
    <section className={styles.fix} aria-label={m.rpFixOnServer}>
      <h4>
        <Server size={14} aria-hidden="true" />
        {m.rpFixOnServer}
      </h4>
      <ol className={styles.steps}>
        {(fix.steps ?? []).map((step, index) => (
          <li key={index}>{step}</li>
        ))}
      </ol>
      {commands.length === 0 ? null : (
        <ul className={styles.commands} aria-label={m.rpCommands}>
          {commands.map((command, index) => (
            <li key={index} className={styles.command}>
              <code>{command}</code>
              <CopyButton text={command} label={m.rpCopyCommand} size="sm" />
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function Note({ tone, icon, children }: { tone?: "warning" | "success"; icon: ReactNode; children: ReactNode }) {
  return (
    <p className={styles.note} data-tone={tone}>
      {icon}
      <span>{children}</span>
    </p>
  );
}

type ReportCardProps = {
  report: ReportDTO;
  /** 打开 GitHub 或关闭之后：调用方刷新自己的列表（待处理页）。 */
  onChanged?: () => void;
};

/**
 * 问题报告卡片（对话里与待处理页共用）。程序问题逐栏列出将要公开的内容，右上角“将公开”、复制完整内容与“不提交”，
 * 底部“在 GitHub 上提交”打开预填好的新建问题页；环境问题附修复方案或处理步骤，底部的按钮把一句话填进调查对话的输入框；
 * 查不出的列经过与证据，底部可关闭或“继续调查”（同样把一句话填进调查对话）。还没处理时顶边金线。
 */
export function ReportCard({ report: snapshot, onChanged }: ReportCardProps) {
  const m = useMessages(stewardMessages);
  const navigate = useNavigate();
  const { report, opened, closed } = useReport(snapshot, onChanged);
  useMutationToast(opened, {});
  useMutationToast(closed, {});
  const body = report.report;
  const verdict = report.verdict;
  if (body === null || verdict === null) return null;
  const ready = report.state === "ready";
  const bug = verdict === "bug";
  const link = bug ? issueLink(body) : null;
  const busy = opened.isPending || closed.isPending;
  const conversation = report.conversation_id;

  const followUp = (text: string) => {
    if (conversation === null) return;
    saveDraft(conversation, text);
    void navigate({ to: "/steward/$conversationId", params: { conversationId: conversation } });
  };
  const submit = () => {
    if (link === null) return;
    window.open(link.url, "_blank", "noopener,noreferrer");
    if (report.opened_on_github_at === null) opened.mutate();
  };

  let foot: ReactNode = null;
  if (!ready) {
    const text = bug && report.opened_on_github_at !== null ? m.rpOpenedAt(formatDateTime(report.opened_on_github_at)) : report.rechecked_at != null && report.rechecked_at === report.closed_at ? m.rpRecheckPassed : m.rpClosed;
    foot = <Note icon={<CircleCheck size={14} aria-hidden="true" />}>{text}</Note>;
  } else if (bug && link !== null) {
    foot =
      report.opened_on_github_at === null ? (
        <>
          {link.truncated ? <Note icon={<TriangleAlert size={14} aria-hidden="true" />}>{m.rpTruncated}</Note> : null}
          <span className={styles.grow} />
          <Button variant="primary" icon={<SquareArrowOutUpRight size={16} />} busy={busy} onClick={submit}>
            {m.rpSubmit}
          </Button>
        </>
      ) : (
        <>
          <Note tone="success" icon={<Check size={14} aria-hidden="true" />}>
            {m.rpOpenedAt(formatDateTime(report.opened_on_github_at))}
          </Note>
          <span className={styles.grow} />
          <Button variant="outline" icon={<SquareArrowOutUpRight size={16} />} onClick={submit}>
            {m.rpReopen}
          </Button>
          <Button busy={busy} onClick={() => closed.mutate()}>
            {m.rpCloseReport}
          </Button>
        </>
      );
  } else if (verdict === "environment" && body.fix !== undefined && conversation !== null) {
    const inApp = body.fix.kind === "in_app";
    foot = (
      <>
        {report.rechecked_at == null ? null : (
          <Note tone="warning" icon={<TriangleAlert size={14} aria-hidden="true" />}>
            {m.rpRecheckFailed(formatDateTime(report.rechecked_at))}
          </Note>
        )}
        <span className={styles.grow} />
        <Button
          variant="primary"
          icon={inApp ? <Wrench size={16} /> : <RefreshCw size={16} />}
          tooltip={inApp ? m.rpApplyFixTip : m.rpRecheckTip}
          onClick={() => followUp(inApp ? m.rpApplyFixMessage : m.rpRecheckMessage)}
        >
          {inApp ? m.rpApplyFix : m.rpRecheck}
        </Button>
      </>
    );
  } else if (verdict === "undetermined") {
    foot = (
      <>
        <span className={styles.grow} />
        <Button busy={busy} onClick={() => closed.mutate()}>
          {m.rpCloseReport}
        </Button>
        {conversation === null ? null : (
          <Button variant="primary" icon={<Search size={16} />} tooltip={m.rpInvestigateTip} onClick={() => followUp(m.rpInvestigateMessage)}>
            {m.rpInvestigate}
          </Button>
        )}
      </>
    );
  }

  return (
    <section className={styles.card} data-awaiting={ready || undefined} aria-label={m.rpReport}>
      <header className={styles.head}>
        <h3 className={styles.title} data-verdict={verdict}>
          <ReportIcon report={report} />
          <span>{body.title}</span>
        </h3>
        {bug && ready ? <PublicMark /> : null}
        {bug ? <CopyButton text={issueText(body)} label={m.rpCopy} /> : null}
        {ready ? <Button variant="icon" icon={<X size={16} />} label={bug ? m.rpDismiss : m.rpClose} disabled={busy} onClick={() => closed.mutate()} /> : null}
      </header>
      <Fields body={body} verdict={verdict} />
      {bug ? <Duplicates issues={body.duplicates} /> : null}
      {verdict === "environment" && body.fix !== undefined ? <Fix fix={body.fix} /> : null}
      {foot === null ? null : <footer className={styles.foot}>{foot}</footer>}
    </section>
  );
}
