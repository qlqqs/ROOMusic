import { EqualApproximately, MoreHorizontal, PencilLine, RefreshCw, Undo2 } from "lucide-react";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, MenuButton, Skeleton, StatusTag, useMutationToast } from "../../../shared/ui";
import { matchConflictText } from "../curation-text";
import { useRefillCorrection, useReleaseCorrections, useRevertAllCorrections, useRevertCorrections } from "../hooks/use-corrections";
import { useUndoDismissal } from "../hooks/use-match-decisions";
import { useRelaxedMatchCounts, useRelaxedRevert, useReleaseRelaxedMatch } from "../hooks/use-relaxed-matches";
import type { RelaxedScope } from "../api/decoders";
import { CorrectionEntry } from "./correction-entry";
import { RevertResult } from "./corrections-row";
import { RelaxedRevertDialog, RelaxedRevertResult } from "./relaxed-revert";
import styles from "./done-sections.module.css";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/**
 * 已处理里一张专辑的模型修正：逐项列出修正前后与出处，每项可以撤销；标题右侧“重新修正”与“全部撤销”。
 * 撤销一项走操作撤销，全部撤销只撤这张专辑（同目录其他专辑的修正保留）。
 */
export function ReleaseCorrections({ releaseId, refresh }: { releaseId: string; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const corrections = useReleaseCorrections(releaseId);
  const revertAll = useRevertCorrections(refresh);
  const revertOne = useUndoDismissal(releaseId, refresh);
  const refill = useRefillCorrection();
  const [confirming, setConfirming] = useState(false);
  useMutationToast(refill, { success: { tone: "info", message: m.correctionRequeued } });
  useMutationToast(revertOne, { success: m.correctionReverted, failure: { messages: { revert_conflict: m.revertConflictChange } } });
  if (corrections.isPending) return <Skeleton label={m.loadingCorrections} lines={3} />;
  if (corrections.isError) return <FailureNotice error={corrections.error} />;
  const item = corrections.data;
  if (item === null) return null;
  return (
    <section className={styles.block} aria-labelledby={`corrections-${releaseId}`}>
      <div className={styles.head}>
        <h3 id={`corrections-${releaseId}`} className={styles.title}>
          <PencilLine size={16} aria-hidden="true" />
          {m.whatChanged}<em>{formatCount(item.fields.length)}</em>
        </h3>
        <span className={styles.actions}>
          <Button icon={<RefreshCw size={16} />} busy={refill.isPending} disabled={refill.isSuccess} onClick={() => refill.mutate(releaseId)}>
            {m.recorrect}
          </Button>
          <Button
            icon={<Undo2 size={16} />}
            onClick={() => {
              revertAll.reset();
              revertAll.renew();
              setConfirming(true);
            }}
          >
            {m.revertAll}
          </Button>
        </span>
      </div>
      {revertAll.isSuccess && !confirming ? <RevertResult reverted={revertAll.data.data.reverted} skipped={revertAll.data.data.skipped} /> : null}
      <ul className={styles.entries}>
        {item.fields.map((entry) => (
          <CorrectionEntry
            key={`${entry.operation_id}:${entry.track_id ?? ""}:${entry.field}:${entry.after}`}
            entry={entry}
            action={
              entry.active ? (
                <Button
                  variant="icon"
                  icon={<Undo2 size={16} />}
                  label={m.revertThis}
                  tooltip={m.revertThis}
                  busy={revertOne.isPending && revertOne.variables === entry.operation_id}
                  onClick={() => revertOne.mutate(entry.operation_id)}
                />
              ) : null
            }
          />
        ))}
      </ul>
      <ConfirmDialog
        open={confirming}
        title={m.revertAlbumCorrectionsQuestion}
        confirmLabel={m.revert}
        pending={revertAll.isPending}
        error={revertAll.isError ? <FailureNotice error={revertAll.error} context="write" /> : undefined}
        onConfirm={() => revertAll.mutate({ scope: "release", releaseId }, { onSuccess: () => setConfirming(false) })}
        onCancel={() => {
          setConfirming(false);
          if (!revertAll.isPending) revertAll.reset();
        }}
      >
        <p>{m.revertAlbumCorrectionsBody}</p>
        <p className={styles.muted}>{m.ignoreNoteLibrary}</p>
      </ConfirmDialog>
    </section>
  );
}

/** 已处理里一张专辑的放宽匹配：认到哪一级、接受的差异与查询时间；“撤销对应”撤掉这次程序写的对应。 */
export function ReleaseRelaxedMatch({ releaseId, refresh }: { releaseId: string; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const relaxed = useReleaseRelaxedMatch(releaseId);
  const undo = useUndoDismissal(releaseId, refresh);
  useMutationToast(undo, { success: m.undoMatchDone, failure: { messages: { revert_conflict: m.revertConflictLater } } });
  if (relaxed.isPending) return <Skeleton label={m.loadingRelaxed} lines={2} />;
  if (relaxed.isError) return <FailureNotice error={relaxed.error} />;
  const item = relaxed.data;
  if (item === null) return null;
  const differences = [...new Set(item.accepted_differences.map(matchConflictText))];
  const external = item.external;
  return (
    <section className={styles.block} aria-labelledby={`relaxed-${releaseId}`}>
      <div className={styles.head}>
        <h3 id={`relaxed-${releaseId}`} className={styles.title}>
          <EqualApproximately size={16} aria-hidden="true" />
          {m.relaxedMatch}<em>{formatDateTime(item.checked_at)}</em>
        </h3>
        <Button icon={<Undo2 size={16} />} busy={undo.isPending} disabled={undo.isSuccess} onClick={() => undo.mutate(item.operation_id)}>
          {m.undoMatch}
        </Button>
      </div>
      <dl className={styles.facts}>
        <dt>{m.matchedTo}</dt>
        <dd>
          {external === null ? (item.level === "release" ? m.levelRelease : m.levelGroup) : m.externalRef(external.title, external.artist)}
          {item.level === "release_group" ? <span className={styles.muted}>{m.groupOnly}</span> : null}
        </dd>
        <dt>{m.acceptedDifferencesLabel}</dt>
        <dd className={styles.tags}>
          {differences.length === 0 ? (
            <span className={styles.muted}>{m.multipleReleasesMatch}</span>
          ) : (
            differences.map((difference) => (
              <StatusTag key={difference} tone="accent">
                {difference}
              </StatusTag>
            ))
          )}
        </dd>
      </dl>
    </section>
  );
}

/**
 * 已处理筛到模型修正或放宽匹配时列表上方的“⋯”：撤销全部模型修正，或撤销全部（只撤发行存疑的）放宽匹配。
 * 两种都分段撤销：确认框里显示进度，中断后可以继续，做完在顶部提示结果。
 */
export function CurationBulkMenu({ category, refresh }: { category: "corrected" | "relaxed"; refresh: () => void }) {
  const m = useMessages(curationMessages);
  const corrections = useRevertAllCorrections(refresh);
  const counts = useRelaxedMatchCounts();
  const relaxed = useRelaxedRevert(refresh);
  const [target, setTarget] = useState<"corrections" | RelaxedScope | null>(null);
  const data = counts.data;
  const state = corrections.state;
  const actions =
    category === "corrected"
      ? [
          {
            id: "revert-corrections",
            label: m.revertAllCorrections,
            danger: true,
            onSelect: () => {
              corrections.reset();
              setTarget("corrections");
            },
          },
        ]
      : [
          { id: "revert-all", label: m.revertAllRelaxed(data === undefined ? null : data.all), danger: true, disabled: data?.all === 0, onSelect: () => openRelaxed("all") },
          {
            id: "revert-uncertain",
            label: m.revertUncertainOnly(data === undefined ? null : data.version_uncertain),
            danger: true,
            disabled: data?.version_uncertain === 0,
            onSelect: () => openRelaxed("version_uncertain"),
          },
        ];
  function openRelaxed(scope: RelaxedScope) {
    relaxed.reset();
    setTarget(scope);
  }
  return (
    <div className={styles.bulk}>
      {corrections.state.phase === "done" ? <RevertResult reverted={corrections.state.count} atLeast={corrections.state.atLeast} skipped={corrections.state.skipped} /> : null}
      <RelaxedRevertResult state={relaxed.state} />
      <MenuButton label={category === "corrected" ? m.bulkCorrections : m.bulkRelaxed} iconOnly icon={<MoreHorizontal size={18} />} actions={actions} />
      <ConfirmDialog
        open={target === "corrections" && (state.phase === "idle" || state.phase === "running" || state.phase === "interrupted")}
        title={m.revertAllCorrectionsQuestion}
        confirmLabel={state.phase === "interrupted" ? m.continueRevert : m.revert}
        pending={state.phase === "running"}
        error={state.phase === "interrupted" ? <FailureNotice error={state.error} context="write" title={m.revertedCorrectionsPartial(state.count)} /> : undefined}
        onConfirm={state.phase === "interrupted" ? corrections.resume : () => corrections.start({ scope: "all" })}
        onCancel={() => {
          setTarget(null);
          if (state.phase !== "running") corrections.reset();
        }}
      >
        <p>{m.revertAllCorrectionsBody}</p>
        <p className={styles.muted}>{m.ignoreNoteLibrary}</p>
        {state.phase === "running" ? (
          <p role="status" aria-live="polite">
            {m.revertedCorrectionsProgress(state.count)}
          </p>
        ) : null}
      </ConfirmDialog>
      <RelaxedRevertDialog
        target={target === "corrections" ? null : target}
        counts={data}
        state={relaxed.state}
        onConfirm={() => {
          if (target !== null && target !== "corrections") relaxed.start(target);
        }}
        onResume={relaxed.resume}
        onCancel={() => {
          setTarget(null);
          if (relaxed.state.phase !== "running") relaxed.reset();
        }}
      />
    </div>
  );
}
