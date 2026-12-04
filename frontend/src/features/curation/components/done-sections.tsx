import { EqualApproximately, MoreHorizontal, PencilLine, RefreshCw, Undo2 } from "lucide-react";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, MenuButton, Skeleton, StatusTag, useMutationToast } from "../../../shared/ui";
import { matchConflictText } from "../curation-text";
import { useRefillCorrection, useReleaseCorrections, useRevertCorrections } from "../hooks/use-corrections";
import { useUndoDismissal } from "../hooks/use-match-decisions";
import { useRelaxedMatchCounts, useRelaxedRevert, useReleaseRelaxedMatch } from "../hooks/use-relaxed-matches";
import type { RelaxedScope } from "../api/decoders";
import { CorrectionEntry } from "./correction-entry";
import { RevertResult } from "./corrections-row";
import { RelaxedRevertDialog, RelaxedRevertResult } from "./relaxed-revert";
import styles from "./done-sections.module.css";

/**
 * 已处理里一张专辑的模型修正：逐项列出修正前后与出处，每项可以撤销；标题右侧“重新修正”与“全部撤销”。
 * 撤销一项走操作撤销，全部撤销只撤这张专辑（同目录其他专辑的修正保留）。
 */
export function ReleaseCorrections({ releaseId, refresh }: { releaseId: string; refresh: () => void }) {
  const corrections = useReleaseCorrections(releaseId);
  const revertAll = useRevertCorrections(refresh);
  const revertOne = useUndoDismissal(releaseId, refresh);
  const refill = useRefillCorrection();
  const [confirming, setConfirming] = useState(false);
  useMutationToast(refill, { success: { tone: "info", message: "已重新加入修正队列，模型稍后将重新修正此目录。" } });
  useMutationToast(revertOne, { success: "已撤销这一项修正。", failure: { messages: { revert_conflict: "之后已有新的修改，无法直接撤销。请在操作记录中查看。" } } });
  if (corrections.isPending) return <Skeleton label="正在加载模型修正…" lines={3} />;
  if (corrections.isError) return <FailureNotice error={corrections.error} />;
  const item = corrections.data;
  if (item === null) return null;
  return (
    <section className={styles.block} aria-labelledby={`corrections-${releaseId}`}>
      <div className={styles.head}>
        <h3 id={`corrections-${releaseId}`} className={styles.title}>
          <PencilLine size={16} aria-hidden="true" />
          改了什么<em>{formatCount(item.fields.length)}</em>
        </h3>
        <span className={styles.actions}>
          <Button icon={<RefreshCw size={16} />} busy={refill.isPending} disabled={refill.isSuccess} onClick={() => refill.mutate(releaseId)}>
            重新修正
          </Button>
          <Button
            icon={<Undo2 size={16} />}
            onClick={() => {
              revertAll.reset();
              revertAll.renew();
              setConfirming(true);
            }}
          >
            全部撤销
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
                  label="撤销这一项"
                  tooltip="撤销这一项"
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
        title="撤销此专辑的模型修正？"
        confirmLabel="撤销"
        pending={revertAll.isPending}
        error={revertAll.isError ? <FailureNotice error={revertAll.error} context="write" /> : undefined}
        onConfirm={() => revertAll.mutate({ scope: "release", releaseId }, { onSuccess: () => setConfirming(false) })}
        onCancel={() => {
          setConfirming(false);
          if (!revertAll.isPending) revertAll.reset();
        }}
      >
        <p>撤销模型为此专辑写入的值，恢复为扫描结果；同一目录中其他专辑的修正保留。</p>
        <p className={styles.muted}>撤销后，相同的值不会再自动写入；需要时可以在“曲库 › 记录 › 已忽略”中取消忽略。</p>
      </ConfirmDialog>
    </section>
  );
}

/** 已处理里一张专辑的放宽匹配：认到哪一级、接受的差异与查询时间；“撤销对应”撤掉这次程序写的对应。 */
export function ReleaseRelaxedMatch({ releaseId, refresh }: { releaseId: string; refresh: () => void }) {
  const relaxed = useReleaseRelaxedMatch(releaseId);
  const undo = useUndoDismissal(releaseId, refresh);
  useMutationToast(undo, { success: "已撤销对应，这张专辑会重新识别。", failure: { messages: { revert_conflict: "之后已有新的处理，无法直接撤销。请在操作记录中查看。" } } });
  if (relaxed.isPending) return <Skeleton label="正在加载放宽匹配…" lines={2} />;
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
          放宽匹配<em>{formatDateTime(item.checked_at)}</em>
        </h3>
        <Button icon={<Undo2 size={16} />} busy={undo.isPending} disabled={undo.isSuccess} onClick={() => undo.mutate(item.operation_id)}>
          撤销对应
        </Button>
      </div>
      <dl className={styles.facts}>
        <dt>对应到</dt>
        <dd>
          {external === null ? (item.level === "release" ? "发行" : "发行组") : `《${external.title}》${external.artist === "" ? "" : ` · ${external.artist}`}`}
          {item.level === "release_group" ? <span className={styles.muted}>（只对应到发行组，没有选定具体版本）</span> : null}
        </dd>
        <dt>接受的差异</dt>
        <dd className={styles.tags}>
          {differences.length === 0 ? (
            <span className={styles.muted}>同一发行组中多个发行都匹配</span>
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
 * 沿用原来的确认框与分段撤销的进度。
 */
export function CurationBulkMenu({ category, refresh }: { category: "corrected" | "relaxed"; refresh: () => void }) {
  const corrections = useRevertCorrections(refresh);
  const counts = useRelaxedMatchCounts();
  const relaxed = useRelaxedRevert(refresh);
  const [target, setTarget] = useState<"corrections" | RelaxedScope | null>(null);
  const data = counts.data;
  const actions =
    category === "corrected"
      ? [
          {
            id: "revert-corrections",
            label: "撤销全部模型修正",
            danger: true,
            onSelect: () => {
              corrections.reset();
              corrections.renew();
              setTarget("corrections");
            },
          },
        ]
      : [
          { id: "revert-all", label: data === undefined ? "撤销全部放宽匹配" : `撤销全部放宽匹配（${formatCount(data.all)} 张）`, danger: true, disabled: data?.all === 0, onSelect: () => openRelaxed("all") },
          {
            id: "revert-uncertain",
            label: data === undefined ? "只撤销发行存疑的" : `只撤销发行存疑的（${formatCount(data.version_uncertain)} 张）`,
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
      {corrections.isSuccess && target === null ? <RevertResult reverted={corrections.data.data.reverted} skipped={corrections.data.data.skipped} /> : null}
      <RelaxedRevertResult state={relaxed.state} />
      <MenuButton label={category === "corrected" ? "模型修正的批量操作" : "放宽匹配的批量操作"} iconOnly icon={<MoreHorizontal size={18} />} actions={actions} />
      <ConfirmDialog
        open={target === "corrections"}
        title="撤销全部模型修正？"
        confirmLabel="撤销"
        pending={corrections.isPending}
        error={corrections.isError ? <FailureNotice error={corrections.error} context="write" /> : undefined}
        onConfirm={() => corrections.mutate({ scope: "all" }, { onSuccess: () => setTarget(null) })}
        onCancel={() => {
          setTarget(null);
          if (!corrections.isPending) corrections.reset();
        }}
      >
        <p>撤销模型修正写入的值，恢复为扫描结果（之后由外部信息或人工修正接管的值保留）。</p>
        <p className={styles.muted}>撤销后，相同的值不会再自动写入；需要时可以在“曲库 › 记录 › 已忽略”中取消忽略。</p>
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
