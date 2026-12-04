import { Check, CircleAlert, CircleCheck, EyeOff, Globe, Link2, Search, SearchX, Undo2 } from "lucide-react";
import { useState, type ReactNode } from "react";
import { isUuid } from "../../../shared/lib/ids";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, FailureNotice, Skeleton, TextField, ToastButton, useMutationToast, VisuallyHidden } from "../../../shared/ui";
import { SOURCE_INACTIVE_REASONS, type IdentificationSourceDTO, type MatchCandidateDTO, type ReleaseMatchResultDTO, type ReleaseMatchResultsDTO } from "../api/decoders";
import { matchConflictText, sourceInactiveText } from "../curation-text";
import { useDismissReleaseSources, useExternalMatch, usePluginCandidates, useSelectMatchCandidate, useUndoDismissal } from "../hooks/use-match-decisions";
import { UndoOperationButton } from "../../governance";
import { DismissForm } from "./dismiss-form";
import styles from "./source-table.module.css";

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
  return (
    <>
      {data.sources.map((source) => {
        const state = rowStateOf(source, data.results.find((result) => result.source === source.id), unidentified);
        if (state === "off") return null;
        const text = state === "matched" ? "已认出" : state === "conflict" ? "分不出版本" : state === "pending" ? "还没查" : state === "dismissed" ? "已确认不匹配" : "没认出";
        return (
          <span key={source.id} className={styles.pill} data-state={state}>
            {state === "matched" ? <CircleCheck size={13} aria-hidden="true" /> : state === "conflict" ? <CircleAlert size={13} aria-hidden="true" /> : <SearchX size={13} aria-hidden="true" />}
            {source.name}
            <VisuallyHidden>：{text}</VisuallyHidden>
          </span>
        );
      })}
    </>
  );
}

/** 从粘贴的内容里取 MusicBrainz 发行编号：编号本身或发行页地址；发行组、录音的地址不收。 */
function parseReleaseId(text: string): { id: string } | { error: string } {
  const trimmed = text.trim();
  if (trimmed === "") return { error: "粘贴 MusicBrainz 发行的编号或地址。" };
  if (/release-group|recording/i.test(trimmed)) return { error: "此处需要发行（release）编号，而不是发行组或录音编号。" };
  const match = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/i.exec(trimmed);
  if (match === null || !isUuid(match[0])) return { error: "无法识别发行编号，应为 36 位编号或发行页地址。" };
  return { id: match[0].toLowerCase() };
}

/** 删除插件不撤销它做过的整理：这张专辑还留着它的结论，灰显一行。 */
function isRemoved(source: IdentificationSourceDTO): boolean {
  return source.inactive_reason === "removed";
}

/** 行首第二行：怎么查的、什么时候查的；停用的来源写原因。 */
function howText(source: IdentificationSourceDTO, result: ReleaseMatchResultDTO | undefined, state: RowState): string {
  if (isRemoved(source)) return "插件已删除";
  if (state === "off") {
    const reason = SOURCE_INACTIVE_REASONS.find((known) => known === source.inactive_reason);
    return (reason === undefined ? null : sourceInactiveText(reason)) ?? "已停用";
  }
  if (state === "unidentified") return "本地线索不足";
  if (result === undefined) return "还没有查询";
  if (result.selection !== null) return `${result.selection.by.kind === "steward" ? "管家选定" : "人工选定"} · ${formatDateTime(result.selection.selected_at)}`;
  const how = result.route === "file_id" ? "按文件编号" : "按名字搜索";
  return result.checked_at === null ? how : `${how} · ${formatDateTime(result.checked_at)}`;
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
  return [candidate.artist, candidate.date.slice(0, 4), candidate.country, candidate.track_count > 0 ? `${formatCount(candidate.track_count)} 首` : ""].filter((part) => part !== "").join(" · ");
}

/** MusicBrainz：粘贴编号或地址，先预览再确认。 */
function MusicBrainzPaste({ releaseId, refresh, next }: { releaseId: string; refresh: () => void; next: ReactNode }) {
  const external = useExternalMatch(releaseId, refresh);
  const [text, setText] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [picked, setPicked] = useState<string | null>(null);
  useMutationToast(external.apply, {
    key: TOAST_KEY,
    success: (data) => ({ tone: "success", message: "已对应到 MusicBrainz 的发行，封面、歌词和信息将在后台补全。", action: withUndo(data.operation_id, next) }),
    failure: { messages: { item_stale: "此专辑的状态已更改，请刷新页面后重新确认。" } },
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
          label="MusicBrainz 发行编号或地址"
          labelHidden
          placeholder="粘贴发行编号或地址"
          value={text}
          error={error}
          disabled={external.preview.isPending || external.apply.isPending}
          onChange={(event) => {
            setText(event.target.value);
            setError(null);
          }}
        />
        <Button type="submit" variant="icon" icon={<Link2 size={16} />} label="预览此发行" busy={external.preview.isPending} />
      </form>
      {picked === null || external.apply.isSuccess ? null : external.preview.isError ? (
        <FailureNotice error={external.preview.error} action={<Button onClick={close}>关闭</Button>} />
      ) : preview === undefined ? (
        <Skeleton label="正在预览此发行…" lines={2} />
      ) : (
        <div className={styles.preview}>
          <p>
            《{preview.edition.title === "" ? "（无标题）" : preview.edition.title}》
            <span className={styles.dim}>
              {" "}
              {[preview.edition.artist, preview.edition.date, preview.edition.track_count === undefined ? "" : `${formatCount(preview.edition.track_count)} 首`].filter((part) => part !== "").join(" · ")}
            </span>
          </p>
          <p className={styles.dim}>{(preview.changes?.length ?? 0) === 0 ? "不更改字段。" : `将更改 ${formatCount(preview.changes?.length ?? 0)} 个字段。`}</p>
          <div className={styles.previewActions}>
            <Button onClick={close} disabled={external.apply.isPending}>
              取消
            </Button>
            <Button variant="primary" icon={<Check size={16} />} busy={external.apply.isPending} onClick={() => external.apply.mutate({ source: "musicbrainz", externalId: picked })}>
              就是这张
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}

/** 冲突的候选：MusicBrainz 按快照选（match-selection），插件直接点名（external-match）。 */
function ConflictCandidates({ releaseId, result, refresh, next }: { releaseId: string; result: ReleaseMatchResultDTO; refresh: () => void; next: ReactNode }) {
  const select = useSelectMatchCandidate(releaseId, refresh);
  const external = useExternalMatch(releaseId, refresh);
  useMutationToast(select, { key: TOAST_KEY, success: (response) => ({ tone: "success", message: "已选定这个版本，字段会按它补齐。", action: withUndo(response.data.selection?.operation_id, next) }), failure: { messages: { item_stale: "候选已更改，请刷新页面后重新确认。" } } });
  useMutationToast(external.apply, { key: TOAST_KEY, success: (data) => ({ tone: "success", message: "已选定这个版本。", action: withUndo(data.operation_id, next) }), failure: { messages: { item_stale: "候选已更改，请刷新页面后重新确认。" } } });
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
            {candidate.conflicts === undefined || candidate.conflicts.length === 0 ? null : <span className={styles.diff}>{[...new Set(candidate.conflicts.map(matchConflictText))].join("、")}</span>}
            <Button icon={<Check size={16} />} disabled={busy || done} onClick={() => pick(candidate)} aria-label={`选这个：${name}`}>
              选这个
            </Button>
          </li>
        );
      })}
    </ul>
  );
}

/** 插件：按名字搜候选，选“就是这张”直接点名（不核对结构，ADR 0012 D12）。 */
function PluginCandidates({ releaseId, source, refresh, next }: { releaseId: string; source: IdentificationSourceDTO; refresh: () => void; next: ReactNode }) {
  const candidates = usePluginCandidates(releaseId, source.id, true);
  const external = useExternalMatch(releaseId, refresh);
  useMutationToast(external.apply, {
    key: TOAST_KEY,
    success: (data) => ({ tone: "success", message: `已对应到 ${source.name} 的专辑，封面、歌词和信息将在后台补全。`, action: withUndo(data.operation_id, next) }),
    failure: { messages: { item_stale: "此专辑的状态已更改，请刷新页面后重新确认。" } },
  });
  if (candidates.isPending) return <Skeleton label={`正在搜索 ${source.name}…`} lines={2} />;
  if (candidates.isError) return <FailureNotice error={candidates.error} />;
  const data = candidates.data;
  if (data.items.length === 0) return <p className={styles.dim}>{source.name} 没有找到《{data.title}》。</p>;
  const local = `${formatCount(data.local_track_count)} 首`;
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
              <span className={differs ? styles.diff : styles.dim} title={differs ? `本地 ${local}` : undefined}>
                {formatCount(item.track_count)} 首
              </span>
            )}
            <Button
              icon={<Check size={16} />}
              busy={external.apply.isPending && external.apply.variables.externalId === item.external_id}
              disabled={external.apply.isPending || external.apply.isSuccess}
              onClick={() => external.apply.mutate({ source: source.id, externalId: item.external_id })}
              aria-label={`就是这张：${name}`}
            >
              就是这张
            </Button>
          </li>
        );
      })}
    </ul>
  );
}

function StateCell({ state, result }: { state: RowState; result: ReleaseMatchResultDTO | undefined }) {
  switch (state) {
    case "matched": {
      const summary = result?.release_summary;
      const facts = summary === undefined ? "" : [summary.track_count === null ? "" : `${formatCount(summary.track_count)} 首`, summary.date?.slice(0, 4) ?? ""].filter((part) => part !== "").join(" · ");
      return (
        <span className={styles.state} data-state="matched">
          <CircleCheck size={15} aria-hidden="true" />
          <span>
            {summary?.title ?? "已认出"}
            {facts === "" ? null : <small>{facts}</small>}
          </span>
        </span>
      );
    }
    case "conflict":
      return (
        <span className={styles.state} data-state="conflict">
          <CircleAlert size={15} aria-hidden="true" />
          {formatCount(result?.candidates.length ?? 0)} 个版本都对得上
        </span>
      );
    case "dismissed":
      return (
        <span className={styles.state} data-state="dismissed">
          <EyeOff size={15} aria-hidden="true" />
          已确认不匹配
        </span>
      );
    case "unidentified":
      return (
        <span className={styles.state} data-state="unmatched">
          <SearchX size={15} aria-hidden="true" />
          线索不足，没法查
        </span>
      );
    case "pending":
      return <span className={styles.state}>还没查</span>;
    case "off":
      return <span className={styles.state} data-state="off">—</span>;
    case "unmatched":
      return (
        <span className={styles.state} data-state="unmatched">
          <SearchX size={15} aria-hidden="true" />
          没有找到
        </span>
      );
  }
}

/** 一个来源一行：名称与查询经过、结论、操作；候选、预览占整行。 */
function SourceRow({ releaseId, source, result, state, refresh, next, locked }: { releaseId: string; source: IdentificationSourceDTO; result: ReleaseMatchResultDTO | undefined; state: RowState; refresh: () => void; next: ReactNode; locked: boolean }) {
  const plugin = source.id !== "musicbrainz";
  const [searching, setSearching] = useState(false);
  const undo = useUndoDismissal(releaseId, refresh);
  useMutationToast(undo, { key: TOAST_KEY, success: "已撤销对应。", failure: { messages: { revert_conflict: "之后已有新的处理，无法直接撤销。请在操作记录中查看。" } } });
  // 人工或管家选定的撤销那次选定；已删除插件的自动对应没有别处可撤，用当前对应的操作。
  const undoMatch = result?.selection?.operation_id ?? (isRemoved(source) ? (result?.operation_id ?? null) : null);
  let action: ReactNode = null;
  const dismissal = result?.dismissal ?? null;
  if (state === "matched" && undoMatch !== null && !undo.isSuccess) {
    action = <Button variant="icon" icon={<Undo2 size={16} />} label={`撤销对应：${source.name}`} tooltip="撤销对应" busy={undo.isPending} onClick={() => undo.mutate(undoMatch)} />;
  } else if (state === "dismissed" && dismissal !== null && !undo.isSuccess) {
    action = (
      <Button variant="icon" icon={<Undo2 size={16} />} label={`撤销确认不匹配：${source.name}`} tooltip={`撤销确认不匹配（${dismissal.reason}）`} busy={undo.isPending} onClick={() => undo.mutate(dismissal.operation_id)} />
    );
  } else if (!locked && (state === "unmatched" || state === "unidentified" || state === "pending")) {
    action = plugin ? (
      <Button icon={<Search size={16} />} aria-expanded={searching} onClick={() => setSearching((open) => !open)}>
        找候选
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
          {plugin ? <small className={styles.plugin}>插件</small> : null}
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
  const dismiss = useDismissReleaseSources(releaseId, refresh);
  const undoDismiss = useUndoDismissal(releaseId, refresh);
  const [confirming, setConfirming] = useState(false);
  useMutationToast(dismiss, {
    key: TOAST_KEY,
    success: (result) => ({
      tone: "success",
      message: "已确认外部来源里没有这张专辑；本地文件变化时才会重新识别。",
      action: (
        <>
          <ToastButton onClick={() => undoDismiss.mutate(result.operation_id)}>撤销</ToastButton>
          {next}
        </>
      ),
    }),
    failure: { messages: { item_stale: "本地文件或识别结论已更改，请刷新页面后重新确认。" } },
  });
  useMutationToast(undoDismiss, { key: TOAST_KEY, success: "已撤销，这张专辑回到待处理。", failure: { messages: { revert_conflict: "之后已有新的处理，无法直接撤销。请在操作记录中查看。" } } });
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
          外部来源
          <em>{locked ? "已确认都不匹配" : verdict === "matched" ? "已认出" : verdict === "conflict" ? "分不出版本" : concluded ? "都没认出" : "还没有结论"}</em>
        </h3>
        {verdict === "matched" || !concluded || locked || confirming ? null : (
          <Button icon={<EyeOff size={16} />} onClick={() => setConfirming(true)}>
            确认都不匹配…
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
