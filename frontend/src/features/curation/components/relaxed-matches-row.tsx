import { EqualApproximately, Layers, MoreHorizontal } from "lucide-react";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Button, ConfirmDialog, FailureNotice, MenuButton, Notice, SettingRow } from "../../../shared/ui";
import type { RelaxedMatchCountsDTO, RelaxedScope } from "../api/decoders";
import { skippedSummary } from "../curation-text";
import { useRelaxedMatchCounts, useRelaxedRevert, type RelaxedRevertState } from "../hooks/use-relaxed-matches";
import styles from "./curation-sections.module.css";

/** 列表一节的锚点：行尾“查看”滚到这里。 */
export const RELAXED_SECTION_ID = "relaxed-matches";

/**
 * “放宽规则匹配”一行（design 1.7）：程序接受了软差异、或同组几版都对得上只认到组的自动匹配，写全部与版本存疑的张数；
 * 行尾菜单查看这些专辑，或整批撤销（全部，或只撤版本存疑的）。撤销分段进行，确认框写明会留下“不再提出”。
 */
export function RelaxedMatchesRow({ refresh }: { refresh: () => void }) {
  const counts = useRelaxedMatchCounts();
  const revert = useRelaxedRevert(refresh);
  const [target, setTarget] = useState<RelaxedScope | null>(null);
  const data = counts.data;
  const open = (scope: RelaxedScope) => {
    revert.reset();
    setTarget(scope);
  };
  const actions = [
    {
      id: "view",
      label: "查看这些专辑",
      onSelect: () => {
        const section = document.getElementById(RELAXED_SECTION_ID);
        section?.scrollIntoView({ block: "start" });
        section?.querySelector("h2")?.focus({ preventScroll: true });
      },
    },
    { id: "revert-all", label: "撤销全部放宽规则匹配", danger: true, disabled: data === undefined || data.all === 0, onSelect: () => open("all") },
    { id: "revert-uncertain", label: "只撤版本存疑的", danger: true, disabled: data === undefined || data.version_uncertain === 0, onSelect: () => open("version_uncertain") },
  ];
  return (
    <>
      <SettingRow label="放宽规则匹配" description="程序接受了条码、时长等差异，或同组几版都对得上、只认到组的自动匹配。" plainLabel>
        <span className={styles.footerRow}>
          <span className={styles.value}>
            <span className={styles.iconLabel} title="全部" role="img" aria-label={data === undefined ? "全部：读取中" : `全部 ${formatCount(data.all)} 张`}>
              <EqualApproximately size={16} aria-hidden="true" />
              <span aria-hidden="true">{data === undefined ? "…" : formatCount(data.all)}</span>
            </span>
            <span aria-hidden="true"> · </span>
            <span className={styles.iconLabel} title="版本存疑" role="img" aria-label={data === undefined ? "版本存疑：读取中" : `版本存疑 ${formatCount(data.version_uncertain)} 张`}>
              <Layers size={16} aria-hidden="true" />
              <span aria-hidden="true">{data === undefined ? "…" : formatCount(data.version_uncertain)}</span>
            </span>
          </span>
          <MenuButton label="放宽规则匹配的更多操作" iconOnly icon={<MoreHorizontal size={18} />} actions={actions} />
        </span>
      </SettingRow>
      {counts.isError ? <FailureNotice error={counts.error} context="read" /> : null}
      <RelaxedRevertResult state={revert.state} onDismiss={revert.reset} />
      <RelaxedRevertDialog
        target={target}
        counts={data}
        state={revert.state}
        onConfirm={() => {
          if (target !== null) revert.start(target);
        }}
        onResume={revert.resume}
        onCancel={() => {
          setTarget(null);
          if (revert.state.phase !== "running") revert.reset();
        }}
      />
    </>
  );
}

function RelaxedRevertDialog({
  target,
  counts,
  state,
  onConfirm,
  onResume,
  onCancel,
}: {
  target: RelaxedScope | null;
  counts: RelaxedMatchCountsDTO | undefined;
  state: RelaxedRevertState;
  onConfirm: () => void;
  onResume: () => void;
  onCancel: () => void;
}) {
  const running = state.phase === "running";
  const interrupted = state.phase === "interrupted";
  const open = target !== null && (state.phase === "idle" || running || interrupted);
  const total = counts === undefined || target === null ? null : target === "all" ? counts.all : counts.version_uncertain;
  const what = target === "version_uncertain" ? "版本存疑的放宽规则匹配" : "全部放宽规则匹配";
  return (
    <ConfirmDialog
      open={open}
      title={`撤销${what}？`}
      confirmLabel={interrupted ? "继续撤销" : "撤销"}
      pending={running}
      error={interrupted ? <FailureNotice error={state.error} context="write" title={`已撤销 ${formatCount(state.releases)} 张，还没有做完`} /> : undefined}
      onConfirm={interrupted ? onResume : onConfirm}
      onCancel={onCancel}
    >
      <p>
        撤掉{total === null ? "这些" : ` ${formatCount(total)} 张`}专辑的外部对应，以及随对应自动补上的资料（之后被别的修改接管的保留）。
      </p>
      <p className={styles.groupNote}>撤销之后，这些对应不会再自动提出；需要时可以在“不再提出”里清除。</p>
      {running ? (
        <p role="status" aria-live="polite">
          已撤销 {formatCount(state.releases)} 张…
        </p>
      ) : null}
    </ConfirmDialog>
  );
}

function RelaxedRevertResult({ state, onDismiss }: { state: RelaxedRevertState; onDismiss: () => void }) {
  if (state.phase !== "done") return null;
  const reasons = skippedSummary(state.skipped);
  return (
    <Notice tone={reasons.length === 0 ? "success" : "info"} action={<Button onClick={onDismiss}>知道了</Button>}>
      {`${state.atLeast ? "至少" : ""}撤销了 ${formatCount(state.releases)} 张`}
      {state.skipped.length === 0 ? "。" : `，跳过 ${formatCount(state.skipped.length)} 项：`}
      {reasons.length === 0 ? null : (
        <ul className={styles.resultList}>
          {reasons.map((reason) => (
            <li key={reason}>{reason}</li>
          ))}
        </ul>
      )}
    </Notice>
  );
}
