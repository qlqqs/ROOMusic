import { Archive, Hourglass, MoreHorizontal, PenLine, RotateCcw } from "lucide-react";
import { useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Button, ConfirmDialog, FailureNotice, MenuButton, Notice, SettingRow } from "../../../shared/ui";
import type { CorrectionProgressDTO } from "../api/decoders";
import { correctionPauseText, skippedSummary } from "../curation-text";
import { useRetryCorrections, useRevertCorrections } from "../hooks/use-corrections";
import styles from "./curation-sections.module.css";

/** 列表一节的锚点：行尾菜单的“查看这些专辑”滚到这里。 */
export const CORRECTIONS_SECTION_ID = "model-corrections";

function scrollToSection() {
  const section = document.getElementById(CORRECTIONS_SECTION_ID);
  section?.scrollIntoView({ block: "start" });
  section?.querySelector("h2")?.focus({ preventScroll: true });
}

/**
 * “模型修正”一行（ADR 0010 第 3 节）：模型只依据本地文件名、目录名与标签修正扫描的解读，每个值都核对过出处。
 * 写当前仍生效的已修正张数、待修正（含正在修正）的目录数，有搁置时写搁置的目录数；拒绝率过高而暂停时另起一行写明原因，行尾“重试”。
 * 行尾菜单：查看这些专辑、重试搁置的目录、撤销全部模型修正（确认框写明会留下“不再提出”）。
 */
export function CorrectionsRow({ correction, refresh }: { correction: CorrectionProgressDTO; refresh: () => void }) {
  const retry = useRetryCorrections();
  const revert = useRevertCorrections(refresh);
  const [confirming, setConfirming] = useState(false);
  const pending = correction.waiting + correction.in_progress;
  const paused = correction.pause_reason !== null;
  const actions = [
    { id: "view", label: "查看这些专辑", onSelect: scrollToSection },
    { id: "retry", label: "重试搁置的目录", disabled: correction.shelved === 0 && !paused, onSelect: () => retry.mutate() },
    {
      id: "revert-all",
      label: "撤销全部模型修正",
      danger: true,
      disabled: correction.corrected_releases === 0,
      onSelect: () => {
        revert.reset();
        revert.renew();
        setConfirming(true);
      },
    },
  ];
  return (
    <>
      <SettingRow label="模型修正" description="模型只依据本地文件名、目录名和标签修正扫描的解读，每个值都核对过出处；对上外部资料后以外部资料为准，出自标签的除外。" plainLabel>
        <span className={styles.footerRow}>
          <span className={styles.value}>
            <span className={styles.iconLabel} title="已修正的专辑" role="img" aria-label={`已修正 ${formatCount(correction.corrected_releases)} 张`}>
              <PenLine size={16} aria-hidden="true" />
              <span aria-hidden="true">{formatCount(correction.corrected_releases)}</span>
            </span>
            <span aria-hidden="true"> · </span>
            <span className={styles.iconLabel} title="待修正的目录" role="img" aria-label={`待修正 ${formatCount(pending)} 个目录`}>
              <Hourglass size={16} aria-hidden="true" />
              <span aria-hidden="true">{formatCount(pending)}</span>
            </span>
            {correction.shelved > 0 ? (
              <>
                <span aria-hidden="true"> · </span>
                <span className={styles.iconLabel} title="搁置的目录：模型三次都没给出可用的结果" role="img" aria-label={`搁置 ${formatCount(correction.shelved)} 个目录`}>
                  <Archive size={16} aria-hidden="true" />
                  <span aria-hidden="true">{formatCount(correction.shelved)}</span>
                </span>
              </>
            ) : null}
          </span>
          <MenuButton label="模型修正的更多操作" iconOnly icon={<MoreHorizontal size={18} />} actions={actions} />
        </span>
      </SettingRow>
      {paused ? (
        <SettingRow label="修正已暂停" plainLabel>
          <span className={styles.footerRow}>
            <span className={styles.value}>{correctionPauseText(correction.rejection_rate)}</span>
            <Button variant="icon" icon={<RotateCcw size={16} />} label="重试模型修正" busy={retry.isPending} onClick={() => retry.mutate()} />
          </span>
        </SettingRow>
      ) : null}
      {retry.isError ? <FailureNotice error={retry.error} context="write" /> : null}
      {revert.isSuccess && !confirming ? <RevertResult reverted={revert.data.data.reverted} skipped={revert.data.data.skipped} onDismiss={revert.reset} /> : null}
      <ConfirmDialog
        open={confirming}
        title="撤销全部模型修正？"
        confirmLabel="撤销"
        pending={revert.isPending}
        error={revert.isError ? <FailureNotice error={revert.error} context="write" /> : undefined}
        onConfirm={() =>
          revert.mutate(
            { scope: "all" },
            {
              onSuccess: () => setConfirming(false),
            },
          )
        }
        onCancel={() => {
          setConfirming(false);
          if (!revert.isPending) revert.reset();
        }}
      >
        <p>撤掉模型修正写入的值，回到扫描的解读（之后被外部资料或人工修正接管的保留）。</p>
        <p className={styles.groupNote}>撤销之后，同样的值不会再自动写入；需要时可以在“不再提出”里清除。</p>
      </ConfirmDialog>
    </>
  );
}

/** 撤销的结果：撤掉几次修正，跳过的按原因汇总。 */
export function RevertResult({ reverted, skipped, onDismiss }: { reverted: number; skipped: readonly { code: string }[]; onDismiss: () => void }) {
  const reasons = skippedSummary(skipped);
  return (
    <Notice tone={reasons.length === 0 ? "success" : "info"} action={<Button onClick={onDismiss}>知道了</Button>}>
      {`撤销了 ${formatCount(reverted)} 次修正`}
      {skipped.length === 0 ? "。" : `，跳过 ${formatCount(skipped.length)} 项：`}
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
