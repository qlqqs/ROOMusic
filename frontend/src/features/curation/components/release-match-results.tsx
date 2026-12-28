import { Ban, Check, CloudAlert, ExternalLink, Hourglass, Minus, RotateCcw, SearchX, Split, Undo2 } from "lucide-react";
import type { ReactNode } from "react";
import { regionName } from "../../catalog";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, Disclosure, FailureNotice, useMutationToast, VisuallyHidden } from "../../../shared/ui";
import { sourceName } from "../../governance";
import { type IdentificationSourceDTO, type MatchReleaseSummaryDTO, type ReleaseMatchResultDTO, UNRESOLVED_STATES, type UnresolvedDTO } from "../api/decoders";
import { matchConflictText, matchMethodText, matchStatusText, unresolvedText } from "../curation-text";
import { identificationStateOf, identificationStateText, resultOf } from "../identification-state";
import { useRecheckRelease, useReleaseMatchResults } from "../hooks/use-curation";
import { useUndoDismissal } from "../hooks/use-match-decisions";
import { type FactTag, FactTags } from "./fact-tags";
import { MatchCandidates } from "./match-candidates";
import styles from "./release-match-results.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/**
 * 专辑详情的管理员区块“外部识别”：每个来源一行，行的结构都一样——
 * 左侧结论图标，中间是对应到的发行（或结论）与一排小标签，右侧来源名与查询时间，行尾是操作。
 * 已匹配写发行名（链到外部资料库）与艺人；有冲突把冲突在哪写成标签，下面列出候选，点一下就能定（ADR 0009 第 6.3 节）。
 * 和本地写法不同的外部写法在“取值来历”的对照里采用，这里不再列。折叠时标题旁写出各来源的结论。来源查询出错、在等重试或线索不足时写明原因。还没有任何来源的记录时不显示。
 */
export function ReleaseMatchResults({ releaseId, refresh }: { releaseId: string; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const results = useReleaseMatchResults(releaseId);
  if (results.data === undefined) return null;
  const { data } = results;
  const unresolved = data.sources.flatMap((source) => {
    const state = UNRESOLVED_STATES.find((known) => known === identificationStateOf(source, resultOf(data, source)));
    return state === undefined ? [] : [{ source, state }];
  });
  const items = data.results.filter((item) => !unresolved.some(({ source }) => source.id === item.source));
  if (items.length + unresolved.length === 0 && !data.recheckable) return null;
  const summary = [
    ...unresolved.map(({ source, state }) => m.sourceStatus(source.name, identificationStateText[state])),
    ...items.map((item) => m.sourceStatus(resultSourceName(item), statusTextOf(item))),
  ].join(m.clauseJoin);
  // “重新查询”针对整张专辑，只放在一行：先是还没有结论的来源，再是有冲突或没认出的，最后是已匹配的；都没有时单独放在上面。
  const recheckRow = unresolved[0]?.source.id ?? items.find((item) => item.status !== "matched")?.source ?? items.find((item) => item.release_summary !== undefined)?.source;
  const recheckFor = (row: string | undefined) => (data.recheckable && row === recheckRow ? <RecheckButton releaseId={releaseId} /> : null);
  return (
    <Disclosure title={m.externalIdentification} detail={summary ? m.paren(summary) : ""}>
      {recheckRow === undefined ? recheckFor(undefined) : null}
      <ul className={styles.list} aria-label={m.resultsBySource}>
        {unresolved.map(({ source, state }) => (
          <UnresolvedRow key={source.id} source={source} state={state} recheck={recheckFor(source.id)} />
        ))}
        {items.map((item) =>
          item.status === "matched" && item.release_summary !== undefined ? (
            <MatchedRow key={item.source} releaseId={releaseId} result={item} summary={item.release_summary} recheck={recheckFor(item.source)} refresh={refresh} />
          ) : (
            <MatchResultRow key={item.source} releaseId={releaseId} result={item} recheck={recheckFor(item.source)} refresh={refresh} />
          ),
        )}
      </ul>
    </Disclosure>
  );
}

/** 结论的说法：确认过不对应的冲突写“已确认不匹配”，不再写“有冲突”。 */
function statusTextOf(result: ReleaseMatchResultDTO): string {
  const m = messagesFor(curationMessages);
  return result.dismissal != null ? m.confirmedNoMatch : matchStatusText[result.status];
}

/** 来源名：插件用接口给的显示名，内置来源按固定名。 */
function resultSourceName(result: Pick<ReleaseMatchResultDTO, "source" | "source_name">): string {
  return result.source_name ?? sourceName(result.source);
}

/** 外部资料库里这个发行的页面；只认得 MusicBrainz。 */
function externalUrl(source: string, id: string | null): string | null {
  return source === "musicbrainz" && id !== null ? `https://musicbrainz.org/release/${id}` : null;
}

/** 已匹配发行的小标签：厂牌、年份、地区、碟曲数（与本地一致时标勾，不一致时提示写出本地的数）、按什么认到的。 */
function summaryTags(summary: MatchReleaseSummaryDTO): FactTag[] {
  const m = messagesFor(curationMessages);
  const tags: FactTag[] = [];
  if (summary.label !== null && summary.label !== "") tags.push({ key: "label", text: summary.label, tip: m.label });
  if (summary.date !== null && summary.date !== "") tags.push({ key: "date", text: summary.date.slice(0, 4), tip: m.releaseDateOf(summary.date) });
  if (summary.country !== null && summary.country !== "") tags.push({ key: "country", text: regionName(summary.country), tip: m.region });
  if (summary.disc_count !== null && summary.track_count !== null) {
    const text = m.discsTracks(summary.disc_count, summary.track_count);
    if (summary.local_disc_count === null || summary.local_track_count === null) tags.push({ key: "count", text });
    else if (summary.local_disc_count === summary.disc_count && summary.local_track_count === summary.track_count) tags.push({ key: "count", text, tone: "ok", tip: m.sameAsLocal });
    else tags.push({ key: "count", text, tone: "warn", tip: m.localIs(summary.local_disc_count, summary.local_track_count) });
  }
  if (summary.method !== null) tags.push({ key: "method", text: matchMethodText[summary.method] ?? summary.method, tip: m.matchBasis });
  return tags;
}

/** 识别过程的标签（两种行共用）：放宽规则放行、按模型线索找到。 */
function processTags(result: ReleaseMatchResultDTO): FactTag[] {
  const m = messagesFor(curationMessages);
  const tags: FactTag[] = [];
  if (result.accepted_differences.length > 0) tags.push({ key: "relaxed", text: m.relaxedMatch, tip: m.acceptedDifferences([...new Set(result.accepted_differences.map(matchConflictText))].join(m.listJoin)) });
  if (result.found_via_hint) tags.push({ key: "hint", text: m.foundViaHint, tip: m.foundViaHintTip });
  return tags;
}

/** 没有对应上的行的标签：冲突在哪（金色档）、候选已撤销、按文件编号查、识别过程。 */
function resultTags(result: ReleaseMatchResultDTO): FactTag[] {
  const m = messagesFor(curationMessages);
  const tags: FactTag[] = [...new Set(result.conflicts.map(matchConflictText))].map((text): FactTag => ({ key: `conflict-${text}`, text, tone: "warn", tip: m.conflictTag }));
  if (result.reason === "candidates_revoked") tags.push({ key: "revoked", text: m.candidatesRevoked });
  if (result.route === "file_id") tags.push({ key: "file-id", text: m.byFileId, tip: m.byFileIdTip });
  return [...tags, ...processTags(result)];
}

const sealIcons = {
  matched: <Check size={16} />,
  conflict: <Split size={16} />,
  unmatched: <Minus size={16} />,
  dismissed: <Ban size={15} />,
  query_error: <CloudAlert size={16} />,
  try_later: <Hourglass size={15} />,
  unidentified: <SearchX size={16} />,
} as const;

/**
 * 一个来源的一行：四栏（结论图标、正文、来源与时间、操作）继承列表的列，几行的来源名与按钮上下对齐。
 * 结论只用图标形状区分；已匹配的图标是金色底，其余是中性底。
 */
function SourceRow({ seal, name, when, children, actions, below }: { seal: keyof typeof sealIcons; name: string; when: ReactNode; children: ReactNode; actions: ReactNode; below?: ReactNode }) {
  return (
    <li className={styles.row}>
      <span className={styles.seal} data-seal={seal} aria-hidden="true">
        {sealIcons[seal]}
      </span>
      <div className={styles.main}>{children}</div>
      <p className={styles.meta}>
        <span className={styles.source}>{name}</span>
        {when === null ? null : <span className={styles.when}>{when}</span>}
      </p>
      <div className={styles.actions}>{actions}</div>
      {/* 候选与出错提示占正文到行尾的整宽，候选的“选择”按钮与行尾操作对齐。 */}
      {below === undefined || below === null ? null : <div className={styles.below}>{below}</div>}
    </li>
  );
}

/** 什么时候查的，或者谁在什么时候选定的。 */
function whenOf(result: ReleaseMatchResultDTO): ReactNode {
  const m = messagesFor(curationMessages);
  if (result.selection !== null) return `${m.pickedBy(result.selection.by.kind === "steward")} ${formatDateTime(result.selection.selected_at)}`;
  return result.checked_at === null ? null : <QueriedAt time={result.checked_at} />;
}

function QueriedAt({ time }: { time: string }) {
  const m = useMessages(curationMessages);
  return (
    <>
      {formatDateTime(time)}
      <VisuallyHidden>{m.querySuffix}</VisuallyHidden>
    </>
  );
}

/** 还没有结论的来源：状态作标题，下面写原因和下次重试的时间。 */
function UnresolvedRow({ source, state, recheck }: { source: IdentificationSourceDTO; state: UnresolvedDTO["state"]; recheck: ReactNode }) {
  const reason = unresolvedText(source);
  const failedAt = source.unresolved?.failed_at ?? null;
  return (
    <SourceRow seal={state} name={source.name} when={failedAt === null ? null : <QueriedAt time={failedAt} />} actions={recheck}>
      <p className={styles.title}>
        <span className={styles.titleText}>{identificationStateText[state]}</span>
      </p>
      {reason === "" ? null : <p className={styles.note}>{reason}</p>}
    </SourceRow>
  );
}

/** 已匹配：对应到的发行一行，下面一排小标签。人工或管家选定的写出谁选定，行尾可以撤销对应。 */
function MatchedRow({ releaseId, result, summary, recheck, refresh }: { releaseId: string; result: ReleaseMatchResultDTO; summary: MatchReleaseSummaryDTO; recheck: ReactNode; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const undo = useUndoDismissal(releaseId, refresh);
  useMutationToast(undo, { success: m.undoMatchDone, failure: { messages: { revert_conflict: m.revertConflictLater } } });
  const selected = result.selection?.operation_id ?? null;
  const url = externalUrl(result.source, summary.external_id);
  const title = summary.title ?? resultSourceName(result);
  const tags = [...summaryTags(summary), ...processTags(result)];
  if (result.version_uncertain === true) tags.push({ key: "uncertain", text: m.versionUncertain, tone: "warn", tip: m.versionUncertainTip });
  return (
    <SourceRow
      seal="matched"
      name={resultSourceName(result)}
      when={whenOf(result)}
      actions={
        <>
          {selected === null ? null : <Button variant="icon" icon={<Undo2 size={16} />} label={m.undoMatch} busy={undo.isPending} disabled={undo.isSuccess} onClick={() => undo.mutate(selected)} />}
          {recheck}
        </>
      }
    >
      <p className={styles.title}>
        <VisuallyHidden>{m.matchedReleaseOf(resultSourceName(result))}</VisuallyHidden>
        {url === null ? (
          <span className={styles.titleText}>{title}</span>
        ) : (
          <a className={styles.titleText} href={url} target="_blank" rel="noreferrer">
            {title}
            <ExternalLink size={13} aria-hidden="true" className={styles.external} />
            <VisuallyHidden>{m.openIn(resultSourceName(result))}</VisuallyHidden>
          </a>
        )}
        {summary.artist === null ? null : <span className={styles.artist}>{summary.artist}</span>}
      </p>
      <FactTags tags={tags} />
    </SourceRow>
  );
}

/**
 * 未匹配、有冲突或已确认不匹配的一行：结论作标题，冲突在哪写成标签；有冲突时下面列出候选。
 * 已确认不匹配时写出理由，行尾可以撤销；候选不再列出（撤销后回到冲突再选）。
 */
function MatchResultRow({ releaseId, result, recheck, refresh }: { releaseId: string; result: ReleaseMatchResultDTO; recheck: ReactNode; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const undo = useUndoDismissal(releaseId, refresh);
  const dismissal = undo.isSuccess ? null : (result.dismissal ?? null);
  const actions = (
    <>
      {dismissal === null ? null : <Button variant="icon" icon={<Undo2 size={16} />} label={m.undoNoMatch} busy={undo.isPending} onClick={() => undo.mutate(dismissal.operation_id)} />}
      {recheck}
    </>
  );
  return (
    <SourceRow
      seal={dismissal === null ? result.status : "dismissed"}
      name={resultSourceName(result)}
      when={whenOf(result)}
      actions={actions}
      below={
        <>
          {result.status === "conflict" && dismissal === null ? <MatchCandidates releaseId={releaseId} source={result.source} snapshotId={result.snapshot_id} candidates={result.candidates} refresh={refresh} /> : null}
          {undo.isError ? <FailureNotice error={undo.error} context="write" messages={{ revert_conflict: m.revertConflictLater }} /> : null}
        </>
      }
    >
      <p className={styles.title}>
        <span className={styles.titleText}>{dismissal === null ? matchStatusText[result.status] : m.confirmedNoMatch}</span>
      </p>
      {dismissal === null ? null : (
        <p className={styles.note}>
          {dismissal.reason}
          <span className={styles.noteWhen}>{m.confirmedAt(formatDateTime(dismissal.created_at))}</span>
        </p>
      )}
      <FactTags tags={resultTags(result)} />
    </SourceRow>
  );
}

/** 重查一次（只走程序）；受理后按钮停用，弹出说明已排上，结果由后台写回。 */
export function RecheckButton({ releaseId }: { releaseId: string }) {
  const m = useMessages(curationMessages);
  const recheck = useRecheckRelease(releaseId);
  useMutationToast(recheck, { success: { tone: "info", message: m.requeued } });
  return (
    <Button
      variant="icon"
      icon={<RotateCcw size={16} />}
      label={recheck.isSuccess ? m.requeuedShort : m.requery}
      onClick={() => recheck.mutate()}
      disabled={recheck.isPending || recheck.isSuccess}
    />
  );
}
