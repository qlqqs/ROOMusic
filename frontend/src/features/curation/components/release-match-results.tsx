import { Check, EqualApproximately, ExternalLink, FileDigit, Lightbulb, RotateCcw, Undo2 } from "lucide-react";
import { regionName } from "../../catalog";
import { formatDateTime } from "../../../shared/lib/time";
import { formatCount } from "../../../shared/lib/number";
import { Button, Disclosure, FailureNotice, useMutationToast, useTooltip, VisuallyHidden } from "../../../shared/ui";
import { sourceName } from "../../governance";
import type { MatchReleaseSummaryDTO, ReleaseMatchResultDTO } from "../api/decoders";
import { matchConflictText, matchMethodText, matchStatusText } from "../curation-text";
import { useRecheckRelease, useReleaseMatchResults } from "../hooks/use-curation";
import { useUndoDismissal } from "../hooks/use-match-decisions";
import { MatchCandidates } from "./match-candidates";
import styles from "./release-match-results.module.css";

/** 查询时间、冲突在哪、接受的差异、按模型线索找到、候选已撤销：写进悬停提示与读屏名，不写成句子。 */
function resultDetails(result: ReleaseMatchResultDTO): string {
  const parts: string[] = [];
  if (result.dismissal != null) parts.push(`${formatDateTime(result.dismissal.created_at)} 确认不匹配：${result.dismissal.reason}`);
  if (result.checked_at !== null) parts.push(`${formatDateTime(result.checked_at)} 查询`);
  if (result.reason === "candidates_revoked") parts.push("候选已撤销");
  if (result.conflicts.length > 0) parts.push(`冲突：${[...new Set(result.conflicts.map(matchConflictText))].join("、")}`);
  if (result.accepted_differences.length > 0) parts.push(`接受的差异：${[...new Set(result.accepted_differences.map(matchConflictText))].join("、")}`);
  if (result.found_via_hint) parts.push("根据模型线索找到");
  if (result.route === "file_id") parts.push("按文件中的编号查找");
  return parts.join(" · ");
}

/**
 * 专辑详情的管理员区块“外部识别”：只回答“对应到了哪个发行”。
 * - 已匹配且有摘要：一行发行名（链到外部资料库）与艺人，下面一排小标签（厂牌、年份、地区、碟曲数是否与本地一致、按什么认到的），行尾查询时间与重新查询。
 * - 其余：结论与平台名（未匹配 · MusicBrainz），查询时间、冲突在哪和“候选已撤销”在悬停提示与读屏名里；有冲突的列出候选，点一下就能定（ADR 0009 第 6.3 节）。
 * 和本地写法不同的外部写法在“取值来历”的对照里采用，这里不再列。折叠时标题旁写出结论。还没有任何来源的记录时不显示。
 */
export function ReleaseMatchResults({ releaseId, refresh }: { releaseId: string; refresh: () => void }) {
  const results = useReleaseMatchResults(releaseId);
  if (results.data === undefined) return null;
  const { results: items, recheckable } = results.data;
  if (items.length === 0 && !recheckable) return null;
  const retryRow = items.find(item => item.status === "conflict" || item.status === "unmatched");
  const summary = items.map((item) => `${statusTextOf(item)} · ${resultSourceName(item)}`).join("；");
  return (
    <Disclosure title="外部识别" detail={summary ? `（${summary}）` : ""}>
      {recheckable && retryRow === undefined && !items.some((item) => item.status === "matched" && item.release_summary !== undefined) ? <RecheckButton releaseId={releaseId} /> : null}
      <ul className={styles.list}>
        {items.map((item) =>
          item.status === "matched" && item.release_summary !== undefined ? (
            <MatchedRow key={item.source} releaseId={releaseId} result={item} summary={item.release_summary} eligible={recheckable === true && retryRow === undefined} />
          ) : (
            <MatchResultRow key={item.source} releaseId={releaseId} result={item} refresh={refresh} eligible={recheckable !== false && item === retryRow} />
          ),
        )}
      </ul>
    </Disclosure>
  );
}

/** 结论的说法：确认过不对应的冲突写“已确认不对应”，不再写“有冲突”。 */
function statusTextOf(result: ReleaseMatchResultDTO): string {
  return result.dismissal != null ? "已确认不匹配" : matchStatusText[result.status];
}

/** 外部资料库里这个发行的页面；只认得 MusicBrainz。 */
/** 来源名：插件用接口给的显示名，内置来源按固定名。 */
function resultSourceName(result: Pick<ReleaseMatchResultDTO, "source" | "source_name">): string {
  return result.source_name ?? sourceName(result.source);
}

function externalUrl(source: string, id: string | null): string | null {
  return source === "musicbrainz" && id !== null ? `https://musicbrainz.org/release/${id}` : null;
}

/** 小标签：一项事实一个；碟曲数与本地一致时标勾，不一致时写出本地的数。 */
function summaryTags(summary: MatchReleaseSummaryDTO): { key: string; text: string; tone?: "ok" | "warn"; tip?: string }[] {
  const tags: { key: string; text: string; tone?: "ok" | "warn"; tip?: string }[] = [];
  if (summary.label !== null && summary.label !== "") tags.push({ key: "label", text: summary.label, tip: "厂牌" });
  if (summary.date !== null && summary.date !== "") tags.push({ key: "date", text: summary.date.slice(0, 4), tip: `发行日期 ${summary.date}` });
  if (summary.country !== null && summary.country !== "") tags.push({ key: "country", text: regionName(summary.country), tip: "地区" });
  if (summary.disc_count !== null && summary.track_count !== null) {
    const text = `${formatCount(summary.disc_count)} 碟 ${formatCount(summary.track_count)} 首`;
    if (summary.local_disc_count === null || summary.local_track_count === null) tags.push({ key: "count", text });
    else if (summary.local_disc_count === summary.disc_count && summary.local_track_count === summary.track_count) tags.push({ key: "count", text, tone: "ok", tip: "与本地的碟数、曲目数一致" });
    else tags.push({ key: "count", text, tone: "warn", tip: `本地为 ${formatCount(summary.local_disc_count)} 碟 ${formatCount(summary.local_track_count)} 首` });
  }
  if (summary.method !== null) tags.push({ key: "method", text: matchMethodText[summary.method] ?? summary.method, tip: "匹配依据" });
  return tags;
}

function SummaryTag({ tag }: { tag: ReturnType<typeof summaryTags>[number] }) {
  const tip = useTooltip(tag.tip);
  return (
    <li className={styles.tag} data-tone={tag.tone === "warn" ? "accent" : "neutral"} {...tip.triggerProps} tabIndex={tag.tip === undefined ? undefined : 0} aria-label={tag.tip === undefined ? undefined : `${tag.tip}：${tag.text}`}>
      {tag.tone === "ok" ? <Check size={11} aria-hidden="true" /> : null}
      <span aria-hidden={tag.tip === undefined ? undefined : true}>{tag.text}</span>
      {tip.tooltip}
    </li>
  );
}

/** 已匹配：对应到的发行一行，下面一排小标签；查询时间与重新查询在行尾。 */
function MatchedRow({ releaseId, result, summary, eligible }: { releaseId: string; result: ReleaseMatchResultDTO; summary: MatchReleaseSummaryDTO; eligible: boolean }) {
  const url = externalUrl(result.source, summary.external_id);
  const title = summary.title ?? resultSourceName(result);
  const tags = summaryTags(summary);
  if (result.accepted_differences.length > 0) tags.push({ key: "relaxed", text: "放宽匹配", tip: `接受的差异：${[...new Set(result.accepted_differences.map(matchConflictText))].join("、")}` });
  if (result.found_via_hint) tags.push({ key: "hint", text: "根据模型线索找到", tip: "候选根据模型提供的查询线索找到，匹配仍按规则核对" });
  if (result.version_uncertain === true) tags.push({ key: "uncertain", text: "发行存疑", tone: "warn", tip: "只匹配了部分曲目，或同一发行组中多个发行都匹配；只补全了封面、年份和专辑艺人" });
  return (
    <li className={styles.matched}>
      <span className={styles.seal} aria-hidden="true">
        <Check size={18} />
      </span>
      <div className={styles.main}>
        <p className={styles.title}>
          <VisuallyHidden>已对应 {resultSourceName(result)} 的发行：</VisuallyHidden>
          {url === null ? (
            <span className={styles.titleText}>{title}</span>
          ) : (
            <a className={styles.titleText} href={url} target="_blank" rel="noreferrer">
              {title}
              <ExternalLink size={13} aria-hidden="true" className={styles.external} />
              <VisuallyHidden>（在 {resultSourceName(result)} 打开）</VisuallyHidden>
            </a>
          )}
          {summary.artist === null ? null : <span className={styles.artist}>{summary.artist}</span>}
        </p>
        <ul className={styles.tags}>
          {tags.map((tag) => (
            <SummaryTag key={tag.key} tag={tag} />
          ))}
        </ul>
      </div>
      {result.checked_at === null ? null : (
        <span className={styles.when}>
          {formatDateTime(result.checked_at)}
          <VisuallyHidden> 查询</VisuallyHidden>
        </span>
      )}
      {eligible ? <RecheckButton releaseId={releaseId} /> : null}
    </li>
  );
}

/**
 * 未匹配、有冲突或已确认不对应的一行。已确认不对应时理由与时间在悬停提示里，行尾可以撤销；候选不再列出（撤销后回到冲突再选）。
 */
function MatchResultRow({ releaseId, result, refresh, eligible }: { eligible: boolean; releaseId: string; result: ReleaseMatchResultDTO; refresh: () => void }) {
  const details = resultDetails(result);
  const tip = useTooltip(details === "" ? undefined : details);
  const undo = useUndoDismissal(releaseId, refresh);
  const dismissal = undo.isSuccess ? null : (result.dismissal ?? null);
  return (
    <li className={styles.row}>
      <span className={styles.result} {...tip.triggerProps}>
        <span className={styles.status} data-status={dismissal === null ? result.status : "dismissed"}>
          {dismissal === null ? matchStatusText[result.status] : "已确认不匹配"}
        </span>
        <span className={styles.platform}>{resultSourceName(result)}</span>
        {/* 放宽规则放行、按线索找到与按文件编号查只用图标标出，说法在同一个悬停提示与读屏名里。 */}
        {result.accepted_differences.length > 0 ? <EqualApproximately size={14} aria-hidden="true" className={styles.mark} data-mark="accepted" /> : null}
        {result.found_via_hint ? <Lightbulb size={14} aria-hidden="true" className={styles.mark} data-mark="hint" /> : null}
        {result.route === "file_id" ? <FileDigit size={14} aria-hidden="true" className={styles.mark} data-mark="file-id" /> : null}
        {details === "" ? null : <VisuallyHidden>，{details}</VisuallyHidden>}
      </span>
      {tip.tooltip}
      {dismissal === null ? null : <Button variant="icon" icon={<Undo2 size={16} />} label="撤销确认不匹配" busy={undo.isPending} onClick={() => undo.mutate(dismissal.operation_id)} />}
      {eligible ? <RecheckButton releaseId={releaseId} /> : null}
      {undo.isError ? <FailureNotice error={undo.error} context="write" messages={{ revert_conflict: "之后已有新的处理，无法直接撤销。请在操作记录中查看。" }} /> : null}
      {result.status === "conflict" && dismissal === null ? (
        <div className={styles.candidates}>
          <MatchCandidates releaseId={releaseId} source={result.source} snapshotId={result.snapshot_id} candidates={result.candidates} refresh={refresh} />
        </div>
      ) : null}
    </li>
  );
}

/** 重查一次（只走程序）；受理后按钮停用，弹出说明已排上，结果由后台写回。 */
export function RecheckButton({ releaseId }: { releaseId: string }) {
  const recheck = useRecheckRelease(releaseId);
  useMutationToast(recheck, { success: { tone: "info", message: "已加入重新查询队列，结果将由后台写入。" } });
  return (
    <Button
      variant="icon"
      icon={<RotateCcw size={16} />}
      label={recheck.isSuccess ? "已加入重新查询队列" : "重新查询"}
      onClick={() => recheck.mutate()}
      disabled={recheck.isPending || recheck.isSuccess}
    />
  );
}
