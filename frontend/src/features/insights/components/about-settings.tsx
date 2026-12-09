import { ArrowUpRight, Blocks, Check, ChevronRight, Code, Copy, Download, MessagesSquare, MessageSquareWarning, Scale, ScrollText, Sparkles, Stethoscope, UsersRound } from "lucide-react";
import { type ReactNode, useEffect, useId, useState } from "react";
import { useViewerScope } from "../../auth";
import { type UpdateCheckDTO, useBuildInfo, useDiagnosticsExport, useSetUpdateCheck, useUpdateCheck } from "../../system";
import { FailureNotice, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast, useTooltip, VisuallyHidden } from "../../../shared/ui";
import { formatDateTime } from "../../../shared/lib/time";
import { handoffPrompts, useStewardEntry, useStewardHandoff } from "../../steward";
import { useAbout } from "../hooks/use-insights";
import { type BuildLine, projectLinks } from "./project-links";
import { COMMUNITY } from "./community-links";
import styles from "./about-settings.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { insightsMessages } from "../messages";

const ICON = 18;

/**
 * 设置 › 关于（所有人）：居中的标志、名称（管理员另见版本与 commit），下面两组列表：
 * 项目（源代码、更新说明、许可、第三方许可）、反馈（反馈问题，管理员另有复制诊断信息）与社群（QQ 群、讨论区）。每行图标、短名称、右侧的值，整行可点。
 * 管理员的管家已接上模型时，反馈组第一行是“通过管家报告问题”：管家调查后写报告，审阅后再打开预填好的 GitHub 表单。
 */
export function AboutSettings({ mark }: { mark: ReactNode }) {
  const m = useMessages(insightsMessages);
  const about = useAbout();
  const { viewer } = useViewerScope();
  return (
    <QueryContent query={about} loading={<Skeleton label={m.loading} lines={3} />}>
      {(data) => (viewer.role === "admin" ? <AdminAbout mark={mark} sourceUrl={data.source_url} /> : <About mark={mark} sourceUrl={data.source_url} build={null} />)}
    </QueryContent>
  );
}

function AdminAbout({ mark, sourceUrl }: { mark: ReactNode; sourceUrl: string }) {
  const build = useBuildInfo();
  const diagnostics = useDiagnosticsExport();
  const update = useUpdateCheck();
  return <About mark={mark} sourceUrl={sourceUrl} build={build.data ?? null} buildPending={build.isPending} diagnostics={diagnostics} update={update.data} />;
}

type AboutProps = {
  mark: ReactNode;
  sourceUrl: string;
  /** null：看不到版本（成员），或管理员读取版本失败。 */
  build: BuildLine | null;
  buildPending?: boolean;
  diagnostics?: ReturnType<typeof useDiagnosticsExport>;
  /** 新版本检查（管理员）；成员与读取前为 undefined。 */
  update?: UpdateCheckDTO | undefined;
};

function About({ mark, sourceUrl, build, buildPending = false, diagnostics, update }: AboutProps) {
  const m = useMessages(insightsMessages);
  const nameId = useId();
  const links = projectLinks(sourceUrl, build);
  const version = build?.version ?? null;
  return (
    <>
      <section className={styles.hero} aria-labelledby={nameId}>
        <span className={styles.plate} aria-hidden="true">
          {mark}
        </span>
        <h2 id={nameId} className={styles.name}>
          ROOMusic
        </h2>
        {build !== null ? <Build build={build} commitUrl={links.commit} /> : buildPending ? <span className={styles.buildPlaceholder} /> : null}
        {update?.update_available === true && update.latest_version !== null && update.release_url !== null ? (
          <a className={styles.newVersion} href={update.release_url} target="_blank" rel="noreferrer" aria-label={m.newVersionNotes(update.latest_version)}>
            {m.newVersion(update.latest_version)}
            <ArrowUpRight size={14} aria-hidden="true" />
          </a>
        ) : null}
      </section>
      <SettingsGroup title={m.project}>
        <ul className={styles.list} data-settings-flush="">
          <LinkRow href={links.source} label={m.sourceCode} icon={links.releaseNotes !== null ? <GitHubMark /> : <Code size={ICON} aria-hidden="true" />} value={links.sourceLabel} />
          {links.releaseNotes === null ? null : (
            <LinkRow
              href={links.releaseNotes}
              label={m.releaseNotes}
              name={version === null ? m.releaseNotes : m.releaseNotesOf(version)}
              icon={<ScrollText size={ICON} aria-hidden="true" />}
              value={version}
            />
          )}
          <LinkRow href={links.license} label={m.license} name={m.licenseName} icon={<Scale size={ICON} aria-hidden="true" />} value="AGPL-3.0" />
          {links.thirdParty === null ? null : <LinkRow href={links.thirdParty} label={m.thirdPartyLicenses} icon={<Blocks size={ICON} aria-hidden="true" />} />}
        </ul>
      </SettingsGroup>
      {update === undefined ? null : <UpdateCheckGroup status={update} />}
      {links.feedback === null && diagnostics === undefined ? null : (
        <SettingsGroup
          title={m.feedback}
          footer={diagnostics === undefined || diagnostics.error === null ? undefined : <FailureNotice error={diagnostics.error} title={m.diagnosticsFailed} />}
        >
          <ul className={styles.list} data-settings-flush="">
            {diagnostics === undefined ? null : <StewardReportRow />}
            {links.feedback === null ? null : <LinkRow href={links.feedback} label={m.reportIssue} icon={<MessageSquareWarning size={ICON} aria-hidden="true" />} value="GitHub Issues" />}
            {diagnostics === undefined ? null : <DiagnosticsRow diagnostics={diagnostics} />}
          </ul>
        </SettingsGroup>
      )}
      <SettingsGroup title={m.community}>
        <ul className={styles.list} data-settings-flush="">
          <QqGroupRow number={COMMUNITY.qqGroup} />
          <LinkRow href={COMMUNITY.discussions} label={m.discussions} icon={<MessagesSquare size={ICON} aria-hidden="true" />} value="GitHub Discussions" />
        </ul>
      </SettingsGroup>
    </>
  );
}

function Build({ build, commitUrl }: { build: BuildLine; commitUrl: string | null }) {
  const m = useMessages(insightsMessages);
  const commit = build.commit?.slice(0, 7) ?? null;
  const tip = useTooltip(commit === null ? undefined : `commit ${commit}`);
  return (
    <p className={styles.build}>
      <span>
        <VisuallyHidden>{m.versionPrefix}</VisuallyHidden>
        {build.version ?? m.devBuild}
      </span>
      {commit === null || commitUrl === null ? null : (
        <>
          <a className={styles.commit} href={commitUrl} target="_blank" rel="noreferrer" {...tip.triggerProps}>
            {commit}
          </a>
          {tip.tooltip}
        </>
      )}
    </p>
  );
}

const updateFailures = { get update_check_forced_off() { return messagesFor(insightsMessages).updateCheckForcedOff; } } as const;

/** 版本更新（管理员）：检查新版本的开关；上次检查失败时在说明里写明，下一轮自动重试。 */
function UpdateCheckGroup({ status }: { status: UpdateCheckDTO }) {
  const m = useMessages(insightsMessages);
  const set = useSetUpdateCheck();
  useMutationToast(set, { failure: { title: m.changeFailed, messages: updateFailures } });
  const enabled = set.isPending ? set.variables : status.enabled;
  const failed = !status.forced_off && status.enabled && status.last_error !== null && status.last_attempt_at !== null;
  const description = status.forced_off
    ? m.checkUpdatesForcedOff
    : failed && status.last_attempt_at !== null
      ? `${m.checkUpdatesDescription} ${m.checkUpdatesFailed(formatDateTime(status.last_attempt_at))}`
      : m.checkUpdatesDescription;
  return (
    <SettingsGroup title={m.updates}>
      <SettingRow label={m.checkUpdates} description={description}>
        {({ controlId, descriptionId }) => (
          <Switch id={controlId} aria-describedby={descriptionId} checked={!status.forced_off && enabled} disabled={status.forced_off || set.isPending} onChange={(next) => set.mutate(next)} />
        )}
      </SettingRow>
    </SettingsGroup>
  );
}

/** 外部链接一行：新标签页打开，行尾斜箭头。name 是读屏名（包含可见的名称），缺省同 label。 */
function LinkRow({ href, label, name, icon, value = null }: { href: string; label: string; name?: string; icon: ReactNode; value?: string | null }) {
  return (
    <li>
      <a className={styles.row} href={href} target="_blank" rel="noreferrer" aria-label={name ?? label}>
        {icon}
        <span className={styles.label}>{label}</span>
        {value === null ? null : <span className={styles.value}>{value}</span>}
        <ArrowUpRight className={styles.trail} size={16} aria-hidden="true" />
      </a>
    </li>
  );
}

/** 管家报告问题（管理员）：开一个新对话并填好请管家调查、写报告的提示，用户写上情况后自己发送。管家被关闭或没接上模型时不显示。 */
function StewardReportRow() {
  const m = useMessages(insightsMessages);
  const { available, configured, name } = useStewardEntry();
  const handoff = useStewardHandoff();
  if (!available || !configured) return null;
  return (
    <li>
      <button type="button" className={styles.row} data-steward-handoff="" onClick={() => handoff(handoffPrompts.reportIssue)}>
        <Sparkles size={ICON} aria-hidden="true" />
        <span className={styles.label}>{m.reportWithSteward(name)}</span>
        <ChevronRight className={styles.trail} size={16} aria-hidden="true" />
      </button>
    </li>
  );
}

function DiagnosticsRow({ diagnostics }: { diagnostics: ReturnType<typeof useDiagnosticsExport> }) {
  const m = useMessages(insightsMessages);
  const label = diagnostics.done !== null ? m.diagnostics(diagnostics.done, "done") : m.diagnostics(diagnostics.delivery, diagnostics.pending ? "pending" : "idle");
  const Trail = diagnostics.done !== null ? Check : diagnostics.delivery === "copy" ? Copy : Download;
  return (
    <li>
      <button
        type="button"
        className={styles.row}
        aria-busy={diagnostics.pending || undefined}
        aria-disabled={diagnostics.pending || undefined}
        onClick={diagnostics.run}
      >
        <Stethoscope size={ICON} aria-hidden="true" />
        <span className={styles.label}>{label}</span>
        <Trail className={styles.trail} data-done={diagnostics.done !== null ? "" : undefined} size={16} aria-hidden="true" />
      </button>
      <span className={styles.liveRegion} role="status">
        {diagnostics.done !== null ? label : ""}
      </span>
    </li>
  );
}

/**
 * QQ 群：整行复制群号，复制后行尾换成对勾、读屏名换成“已复制”，两秒后复原。
 * 加群分享链接里带着分享人的 QQ 号，所以不放链接。浏览器不提供剪贴板接口时（经 http 访问局域网里的实例）只显示群号，手动选中复制。
 */
function QqGroupRow({ number }: { number: string }) {
  const m = useMessages(insightsMessages);
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 2000);
    return () => window.clearTimeout(timer);
  }, [copied]);
  const icon = <UsersRound size={ICON} aria-hidden="true" />;
  if (typeof navigator === "undefined" || navigator.clipboard === undefined || !window.isSecureContext) {
    return (
      <li>
        <div className={styles.row} data-static="">
          {icon}
          <span className={styles.label}>{m.qqGroup}</span>
          <span className={styles.value}>{number}</span>
        </div>
      </li>
    );
  }
  const Trail = copied ? Check : Copy;
  return (
    <li>
      <button
        type="button"
        className={styles.row}
        aria-label={copied ? m.copiedQqGroup(number) : m.copyQqGroup(number)}
        onClick={() => {
          void navigator.clipboard.writeText(number).then(() => setCopied(true));
        }}
      >
        {icon}
        <span className={styles.label}>{m.qqGroup}</span>
        <span className={styles.value}>{number}</span>
        <Trail className={styles.trail} data-done={copied ? "" : undefined} size={16} aria-hidden="true" />
      </button>
      <span className={styles.liveRegion} role="status">
        {copied ? m.copiedQqGroup(number) : ""}
      </span>
    </li>
  );
}

/** GitHub 的标志（lucide 不再提供品牌图标），用于指向 GitHub 仓库的源代码链接。 */
function GitHubMark() {
  return (
    <svg width={ICON} height={ICON} viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
      <path d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82.64-.18 1.32-.27 2-.27.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.013 8.013 0 0016 8c0-4.42-3.58-8-8-8z" />
    </svg>
  );
}
