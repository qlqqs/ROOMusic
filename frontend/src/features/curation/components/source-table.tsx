import { Check, CircleAlert, CircleCheck, EyeOff, Globe, Link2, Search, SearchX, Undo2 } from "lucide-react";
import { type ReactNode, useState } from "react";
import { isUuid } from "../../../shared/lib/ids";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, FailureNotice, Skeleton, TextField, ToastButton, useMutationToast, VisuallyHidden } from "../../../shared/ui";
import { type IdentificationSourceDTO, type MatchCandidateDTO, type ReleaseMatchResultDTO, type ReleaseMatchResultsDTO, SOURCE_INACTIVE_REASONS } from "../api/decoders";
import { matchConflictText, sourceInactiveText } from "../curation-text";
import { useDismissReleaseSources, useExternalMatch, usePluginCandidates, useSelectMatchCandidate, useUndoDismissal } from "../hooks/use-match-decisions";
import { UndoOperationButton } from "../../governance";
import { DismissForm } from "./dismiss-form";
import styles from "./source-table.module.css";
import { messagesFor, punct, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

const TOAST_KEY = "release-sources";

type SourceTableProps = {
  releaseId: string;
  data: ReleaseMatchResultsDTO;
  /** MusicBrainz 线索不足、没法查（问题里的“无法识别”）：MB 那一行写成这个状态。 */
  unidentified: boolean;
  refresh: () => void;
  /** 成功提示里“撤销”之后的“下一项”。 */
  next?: ReactNode;
};

type RowState = "matched" | "unmatched" | "conflict" | "dismissed" | "unidentified" | "pending" | "off";

function rowStateOf(source: IdentificationSourceDTO, result: ReleaseMatchResultDTO | undefined, unidentified: boolean): RowState {
  if (!source.enabled || !source.active) return result?.status === "matched" ? "matched" : "off";
  if (result === undefined) return source.id === "musicbrainz" && unidentified ? "unidentified" : "pending";
  if (result.dismissal != null) return "dismissed";
  return result.status;
}

/** 整张专辑的来源结论：有任一来源认出就算认出（ADR 0012 D5）。 */
export function sourcesVerdict(data: ReleaseMatchResultsDTO, unidentified: boolean): "matched" | "conflict" | "unmatched" {
  const states = data.sources.map((source) => rowStateOf(source, data.results.find((result) => result.source === source.id), unidentified));
  if (states.includes("matched")) return "matched";
  if (states.includes("conflict")) return "conflict";
  return "unmatched";
}

/** 来源状态小标签（专辑头部）：认出、分不出、没认出各一个图标；停用的来源不列。 */
export function SourcePills({ data, unidentified }: { data: ReleaseMatchResultsDTO; unidentified: boolean }) {
  const m = useMessages(curationMessages);
  return (
    <>
      {data.sources.map((source) => {
        const state = rowStateOf(source, data.results.find((result) => result.source === source.id), unidentified);
        if (state === "off") return null;
        const text = state === "matched" ? m.stateMatched : state === "conflict" ? m.stateConflict : state === "pending" ? m.statePending : state === "dismissed" ? m.confirmedNoMatch : m.stateUnmatched;
        return (
          <span key={source.id} className={styles.pill} data-state={state}>
            {state === "matched" ? <CircleCheck size={13} aria-hidden="true" /> : state === "conflict" ? <CircleAlert size={13} aria-hidden="true" /> : <SearchX size={13} aria-hidden="true" />}
            {source.name}
            <VisuallyHidden>{m.colonText(text)}</VisuallyHidden>
          </span>
        );
      })}
    </>
  );
}

/** 从粘贴的内容里取 MusicBrainz 发行编号：编号本身或发行页地址；发行组、录音的地址不收。 */
function parseReleaseId(text: string): { id: string } | { error: string } {
  const m = messagesFor(curationMessages);
  const trimmed = text.trim();
  if (trimmed === "") return { error: m.pasteMbid };
  if (/release-group|recording/i.test(trimmed)) return { error: m.notReleaseId };
  const match = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i.exec(trimmed);
  if (match === null || !isUuid(match[0])) return { error: m.badReleaseId };
  return { id: match[0].toLowerCase() };
}

/** 删除插件不撤销它做过的整理：这张专辑还留着它的结论，灰显一行。 */
function isRemoved(source: IdentificationSourceDTO): boolean {
  return source.inactive_reason === "removed";
}

/** 行首第二行：怎么查的（不认识的查法不写）、什么时候查的；停用的来源写原因。 */
function howText(source: IdentificationSourceDTO, result: ReleaseMatchResultDTO | undefined, state: RowState): string {
  const m = messagesFor(curationMessages);
  if (isRemoved(source)) return m.pluginRemoved;
  if (state === "off") {
    const reason = SOURCE_INACTIVE_REASONS.find((known) => known === source.inactive_reason);
    return (reason === undefined ? null : sourceInactiveText(reason)) ?? m.disabled;
  }
  if (state === "unidentified") return m.localCluesInsufficient;
  if (result === undefined) return m.notQueried;
  if (result.selection !== null) return m.pickedAt(result.selection.by.kind === "steward", formatDateTime(result.selection.selected_at));
  const how = result.route === undefined ? m.byName : result.route === "file_id" ? m.byFileId : null;
  return [how, result.checked_at === null ? null : formatDateTime(result.checked_at)].filter((part) => part !== null).join(" · ");
}

/** 对应、选定成功的提示：先“撤销”（撤掉这次操作），再“下一项”。 */
function withUndo(operationId: string | undefined, next: ReactNode): ReactNode {
  return (
    <>
      {operationId === undefined ? null : <UndoOperationButton operationId={operationId} />}
      {next}
    </>
  );
}

function candidateFacts(candidate: MatchCandidateDTO): string {
  const m = messagesFor(curationMessages);
  return [candidate.artist, candidate.date.slice(0, 4), candidate.country, candidate.track_count > 0 ? m.trackCount(candidate.track_count) : ""].filter((part) => part !== "").join(" · ");
}

/** MusicBrainz：粘贴编号或地址，先预览再确认。 */
function MusicBrainzPaste({ releaseId, refresh, next }: { releaseId: string; refresh: () => void; next: ReactNode }) {
  const m = useMessages(curationMessages);
  const external = useExternalMatch(releaseId, refresh);
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [picked, setPicked] = useState<string | null>(null);
  useMutationToast(external.apply, {
    key: TOAST_KEY,
    success: (data) => ({ tone: "success", message: m.matchedMbRelease, action: withUndo(data.operation_id, next) }),
    failure: { messages: { item_stale: m.albumStale } },
  });
  const close = () => {
    setPicked(null);
    external.preview.reset();
  };
  const preview = external.preview.data;
  return (
    <div className={styles.paste}>
      <form
        className={styles.pasteRow}
        onSubmit={(event) => {
          event.preventDefault();
          const parsed = parseReleaseId(text);
          if ("error" in parsed) {
            setError(parsed.error);
            return;
          }
          setPicked(parsed.id);
          external.preview.reset();
          external.preview.mutate({ source: "musicbrainz", externalId: parsed.id });
        }}
      >
        <TextField
          label={m.mbIdOrUrl}
          labelHidden
          placeholder={m.pasteIdPlaceholder}
          value={text}
          error={error}
          disabled={external.preview.isPending || external.apply.isPending}
          onChange={(event) => {
            setText(event.target.value);
            setError(null);
          }}
        />
        <Button type="submit" variant="icon" icon={<Link2 size={16} />} label={m.previewRelease} busy={external.preview.isPending} />
      </form>
      {picked === null || external.apply.isSuccess ? null : external.preview.isError ? (
        <FailureNotice error={external.preview.error} action={<Button onClick={close}>{m.close}</Button>} />
      ) : preview === undefined ? (
        <Skeleton label={m.previewing} lines={2} />
      ) : (
        <div className={styles.preview}>
          <p>
            {punct().work(preview.edition.title === "" ? m.untitled : preview.edition.title)}
            <span className={styles.dim}>
              {" "}
              {[preview.edition.artist, preview.edition.date, preview.edition.track_count === undefined ? "" : m.trackCount(preview.edition.track_count)].filter((part) => part !== "").join(" · ")}
            </span>
          </p>
          <p className={styles.dim}>{(preview.changes?.length ?? 0) === 0 ? m.noFieldChanges : m.willChangeFields(preview.changes?.length ?? 0)}</p>
          <div className={styles.previewActions}>
            <Button onClick={close} disabled={external.apply.isPending}>
              {m.cancel}
            </Button>
            <Button variant="primary" icon={<Check size={16} />} busy={external.apply.isPending} onClick={() => external.apply.mutate({ source: "musicbrainz", externalId: picked })}>
              {m.thisIsIt}
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}

/** 冲突的候选：MusicBrainz 按快照选（match-selection），插件直接点名（external-match）。 */
function ConflictCandidates({ releaseId, result, refresh, next }: { releaseId: string; result: ReleaseMatchResultDTO; refresh: () => void; next: ReactNode }) {
  const m = useMessages(curationMessages);
  const select = useSelectMatchCandidate(releaseId, refresh);
  const external = useExternalMatch(releaseId, refresh);
  useMutationToast(select, { key: TOAST_KEY, success: (response) => ({ tone: "success", message: m.versionPicked, action: withUndo(response.data.selection?.operation_id, next) }), failure: { messages: { item_stale: m.candidateStale } } });
  useMutationToast(external.apply, { key: TOAST_KEY, success: (data) => ({ tone: "success", message: m.versionPickedShort, action: withUndo(data.operation_id, next) }), failure: { messages: { item_stale: m.candidateStale } } });
  const busy = select.isPending || external.apply.isPending;
  const done = select.isSuccess || external.apply.isSuccess;
  const pick = (candidate: MatchCandidateDTO) => {
    if (result.source === "musicbrainz" && result.snapshot_id !== null) select.mutate({ source: result.source, snapshotId: result.snapshot_id, externalId: candidate.external_id });
    else external.apply.mutate({ source: result.source, externalId: candidate.external_id });
  };
  return (
    <ul className={styles.candidates}>
      {result.candidates.map((candidate) => {
        const name = candidate.title === "" ? candidate.external_id.slice(0, 8) : candidate.title;
        return (
          <li key={candidate.external_id} className={styles.candidate}>
            <span className={styles.candidateText}>
              <b>{name}</b>
              <span className={styles.dim}>{candidateFacts(candidate)}</span>
            </span>
            {candidate.conflicts === undefined || candidate.conflicts.length === 0 ? null : <span className={styles.diff}>{[...new Set(candidate.conflicts.map(matchConflictText))].join(m.listJoin)}</span>}
            <Button icon={<Check size={16} />} disabled={busy || done} onClick={() => pick(candidate)} aria-label={m.pickThis(name)}>
              {m.pickThisShort}
            </Button>
          </li>
        );
      })}
    </ul>
  );
}

/** 插件：按名字搜候选，选“就是这张”直接点名（不核对结构，ADR 0012 D12）。 */
function PluginCandidates({ releaseId, source, refresh, next }: { releaseId: string; source: IdentificationSourceDTO; refresh: () => void; next: ReactNode }) {
  const m = useMessages(curationMessages);
  const candidates = usePluginCandidates(releaseId, source.id, true);
  const external = useExternalMatch(releaseId, refresh);
  useMutationToast(external.apply, {
    key: TOAST_KEY,
    success: (data) => ({ tone: "success", message: m.matchedSourceAlbum(source.name), action: withUndo(data.operation_id, next) }),
    failure: { messages: { item_stale: m.albumStale } },
  });
  if (candidates.isPending) return <Skeleton label={m.searching(source.name)} lines={2} />;
  if (candidates.isError) return <FailureNotice error={candidates.error} />;
  const data = candidates.data;
  if (data.items.length === 0) return <p className={styles.dim}>{m.notFoundIn(source.name, data.title)}</p>;
  const local = m.trackCount(data.local_track_count);
  return (
    <ul className={styles.candidates}>
      {data.items.map((item) => {
        const name = item.title === "" ? item.external_id : item.title;
        const differs = (item.track_count !== null && item.track_count !== data.local_track_count) || (item.disc_count !== null && item.disc_count !== data.local_disc_count);
        return (
          <li key={item.external_id} className={styles.candidate}>
            <span className={styles.candidateText}>
              <b>{name}</b>
              <span className={styles.dim}>{item.artist}</span>
            </span>
            {item.track_count === null ? <span /> : (
              <span className={differs ? styles.diff : styles.dim} title={differs ? m.localTracks(local) : undefined}>
                {m.trackCount(item.track_count)}
              </span>
            )}
            <Button
              icon={<Check size={16} />}
              busy={external.apply.isPending && external.apply.variables.externalId === item.external_id}
              disabled={external.apply.isPending || external.apply.isSuccess}
              onClick={() => external.apply.mutate({ source: source.id, externalId: item.external_id })}
              aria-label={m.thisIsItNamed(name)}
            >
              {m.thisIsIt}
            </Button>
          </li>
        );
      })}
    </ul>
  );
}

function StateCell({ state, result }: { state: RowState; result: ReleaseMatchResultDTO | undefined }) {
  const m = useMessages(curationMessages);
  switch (state) {
    case "matched": {
      const summary = result?.release_summary;
      const facts = summary === undefined ? "" : [summary.track_count === null ? "" : m.trackCount(summary.track_count), summary.date?.slice(0, 4) ?? ""].filter((part) => part !== "").join(" · ");
      return (
        <span className={styles.state} data-state="matched">
          <CircleCheck size={15} aria-hidden="true" />
          <span>
            {summary?.title ?? m.stateMatched}
            {facts === "" ? null : <small>{facts}</small>}
          </span>
        </span>
      );
    }
    case "conflict":
      return (
        <span className={styles.state} data-state="conflict">
          <CircleAlert size={15} aria-hidden="true" />
          {m.versionsAllFit(result?.candidates.length ?? 0)}
        </span>
      );
    case "dismissed":
      return (
        <span className={styles.state} data-state="dismissed">
          <EyeOff size={15} aria-hidden="true" />
          {m.confirmedNoMatch}
        </span>
      );
    case "unidentified":
      return (
        <span className={styles.state} data-state="unmatched">
          <SearchX size={15} aria-hidden="true" />
          {m.tooFewCluesShort}
        </span>
      );
    case "pending":
      return <span className={styles.state}>{m.statePending}</span>;
    case "off":
      return <span className={styles.state} data-state="off">—</span>;
    case "unmatched":
      return (
        <span className={styles.state} data-state="unmatched">
          <SearchX size={15} aria-hidden="true" />
          {m.notFound}
        </span>
      );
  }
}

/** 一个来源一行：名称与查询经过、结论、操作；候选、预览占整行。 */
function SourceRow({ releaseId, source, result, state, refresh, next, locked }: { releaseId: string; source: IdentificationSourceDTO; result: ReleaseMatchResultDTO | undefined; state: RowState; refresh: () => void; next: ReactNode; locked: boolean }) {
  const m = useMessages(curationMessages);
  const plugin = source.id !== "musicbrainz";
  const [searching, setSearching] = useState(false);
  const undo = useUndoDismissal(releaseId, refresh);
  useMutationToast(undo, { key: TOAST_KEY, success: m.undoMatchDoneShort, failure: { messages: { revert_conflict: m.revertConflictLater } } });
  // 人工或管家选定的撤销那次选定；已删除插件的自动对应没有别处可撤，用当前对应的操作。
  const undoMatch = result?.selection?.operation_id ?? (isRemoved(source) ? (result?.operation_id ?? null) : null);
  let action: ReactNode = null;
  const dismissal = result?.dismissal ?? null;
  if (state === "matched" && undoMatch !== null && !undo.isSuccess) {
    action = <Button variant="icon" icon={<Undo2 size={16} />} label={m.undoMatchNamed(source.name)} tooltip={m.undoMatch} busy={undo.isPending} onClick={() => undo.mutate(undoMatch)} />;
  } else if (state === "dismissed" && dismissal !== null && !undo.isSuccess) {
    action = (
      <Button variant="icon" icon={<Undo2 size={16} />} label={m.undoNoMatchNamed(source.name)} tooltip={m.undoNoMatchTip(dismissal.reason)} busy={undo.isPending} onClick={() => undo.mutate(dismissal.operation_id)} />
    );
  } else if (!locked && (state === "unmatched" || state === "unidentified" || state === "pending")) {
    action = plugin ? (
      <Button icon={<Search size={16} />} aria-expanded={searching} onClick={() => setSearching((open) => !open)}>
        {m.findCandidates}
      </Button>
    ) : null;
  }
  const full =
    locked || state === "off" ? null : state === "conflict" && result !== undefined ? (
      <ConflictCandidates releaseId={releaseId} result={result} refresh={refresh} next={next} />
    ) : !plugin && (state === "unmatched" || state === "unidentified" || state === "pending") ? (
      <MusicBrainzPaste releaseId={releaseId} refresh={refresh} next={next} />
    ) : plugin && searching && (state === "unmatched" || state === "unidentified" || state === "pending") ? (
      <PluginCandidates releaseId={releaseId} source={source} refresh={refresh} next={next} />
    ) : null;
  return (
    <li className={styles.row} data-off={state === "off" || isRemoved(source) ? "" : undefined}>
      <span className={styles.name}>
        <b>
          {source.name}
          {plugin ? <small className={styles.plugin}>{m.pluginTag}</small> : null}
        </b>
        <small>{howText(source, result, state)}</small>
      </span>
      <StateCell state={state} result={result} />
      <span className={styles.action}>{action}</span>
      {full === null ? null : <div className={styles.full}>{full}</div>}
    </li>
  );
}

/**
 * 外部来源对照：所有能识别专辑的来源按识别顺序并排，停用的灰显。MusicBrainz 可以粘贴编号或在候选里选，插件可以按名字找候选、选“就是这张”；
 * 人工或管家选定的可以撤销对应。都没认出时标题右侧“确认都不匹配…”：一次忽略所有来源，本地文件变了才重新识别，可以撤销。
 */
export function SourceTable({ releaseId, data, unidentified, refresh, next }: SourceTableProps) {
  const m = useMessages(curationMessages);
  const dismiss = useDismissReleaseSources(releaseId, refresh);
  const undoDismiss = useUndoDismissal(releaseId, refresh);
  const [confirming, setConfirming] = useState(false);
  useMutationToast(dismiss, {
    key: TOAST_KEY,
    success: (result) => ({
      tone: "success",
      message: m.dismissedToast,
      action: (
        <>
          <ToastButton onClick={() => undoDismiss.mutate(result.operation_id)}>{m.undo}</ToastButton>
          {next}
        </>
      ),
    }),
    failure: { messages: { item_stale: m.localChanged } },
  });
  useMutationToast(undoDismiss, { key: TOAST_KEY, success: m.undoDismissDone, failure: { messages: { revert_conflict: m.revertConflictLater } } });
  const verdict = sourcesVerdict(data, unidentified);
  // 没有任何来源给出“没认出”（都停用或还没查）时，不说“都没认出”，也没有可以确认不匹配的结论。
  const states = data.sources.map((source) => rowStateOf(source, data.results.find((result) => result.source === source.id), unidentified));
  const concluded = states.some((state) => state === "unmatched" || state === "conflict" || state === "unidentified");
  const locked = (dismiss.isSuccess && !undoDismiss.isSuccess) || (!concluded && states.includes("dismissed"));
  return (
    <section className={styles.block} aria-labelledby={`sources-${releaseId}`}>
      <div className={styles.head}>
        <h3 id={`sources-${releaseId}`} className={styles.title}>
          <Globe size={16} aria-hidden="true" />
          {m.externalSources}
          <em>{locked ? m.allNoMatch : verdict === "matched" ? m.stateMatched : verdict === "conflict" ? m.stateConflict : concluded ? m.allUnmatched : m.noConclusion}</em>
        </h3>
        {verdict === "matched" || !concluded || locked || confirming ? null : (
          <Button icon={<EyeOff size={16} />} onClick={() => setConfirming(true)}>
            {m.confirmNoneMatchEllipsis}
          </Button>
        )}
      </div>
      {confirming && !dismiss.isSuccess ? (
        <DismissForm
          busy={dismiss.isPending}
          onCancel={() => setConfirming(false)}
          onConfirm={(reason) => dismiss.mutate(reason)}
        />
      ) : null}
      <ul className={styles.table}>
        {data.sources.map((source) => {
          const result = data.results.find((candidate) => candidate.source === source.id);
          return (
            <SourceRow
              key={source.id}
              releaseId={releaseId}
              source={source}
              result={result}
              state={rowStateOf(source, result, unidentified)}
              refresh={refresh}
              next={next}
              locked={locked}
            />
          );
        })}
      </ul>
    </section>
  );
}
