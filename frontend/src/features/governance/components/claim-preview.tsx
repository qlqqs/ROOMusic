import { ArrowRight, RotateCcw, Shield } from "lucide-react";
import type { ReactNode } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { Button, LoadFailure, Notice, Skeleton } from "../../../shared/ui";
import type { ClaimDetailDTO, ClaimPreviewDTO } from "../api/decoders";
import { claimActionLabel, claimItemText } from "../claim-text";
import { useClaimPreview } from "../hooks/use-claims";
import type { ReleaseCommands } from "../hooks/use-release-commands";
import styles from "./claim-preview.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type ClaimPreviewProps = {
  detail: ClaimDetailDTO;
  /** 选中的新版本；没有时不显示预览。 */
  targetId: string | undefined;
  commands: ReleaseCommands;
};

/** 去向的图标：迁移是箭头，保留新版本已有的是盾，改回自动选择是回转；文字仍在旁边。 */
const actionIcons: Readonly<Record<ClaimPreviewDTO["items"][number]["action"], ReactNode>> = {
  move: <ArrowRight size={13} aria-hidden="true" />,
  skip: <Shield size={13} aria-hidden="true" />,
  reset: <RotateCcw size={13} aria-hidden="true" />,
};

function PreviewItems({ preview, detail }: { preview: ClaimPreviewDTO; detail: ClaimDetailDTO }) {
  const m = useMessages(governanceMessages);
  return (
    <ul className={styles.items} aria-label={m.cpItems}>
      {preview.items.map((item, index) => {
        const text = claimItemText(item, detail);
        return (
          <li key={[item.kind, item.track, item.object, item.source, item.subject, item.value_hash, item.field ?? item.issue ?? item.group ?? index].filter((part) => part !== undefined).join("-")} className={styles.item} data-action={item.action}>
            <span className={styles.action}>
              {actionIcons[item.action]}
              {claimActionLabel(item)}
            </span>
            <span className={styles.text}>
              <span className={styles.heading}>{text.heading}</span>
              <span>{text.body}</span>
            </span>
          </li>
        );
      })}
    </ul>
  );
}

/**
 * 认领的预览与提交：选中新版本之后逐项说明旧版本上的修改会怎么处理（迁移、因为新版本已有而保留、默认版本改回自动选择、缺失曲目的核对不迁移，
 * 以及迁过去的核对在新版本上是否立即生效），按钮是“认领到《…》”。预览就是确认，不弹二次确认；结果也可以撤销。
 * 预览带令牌与两个版本的版本号，提交时一并带回：页面打开之后又扫描或修改过，后端拒绝（claim_changed、revision_conflict），预览随之重新读取。
 */
export function ClaimPreview({ detail, targetId, commands }: ClaimPreviewProps) {
  const m = useMessages(governanceMessages);
  const preview = useClaimPreview(detail.release.id, targetId);
  const pending = commands.state.status === "pending" && commands.state.command.kind === "claim";
  const uncertain = commands.state.status === "failed" && commands.state.command.kind === "claim" && commands.state.uncertain;
  if (targetId === undefined) return null;

  if (preview.status === "error") {
    const failure = failureOf(preview.error);
    if (isHttpFailure(failure, 404, "not_found")) return <Notice tone="warning">{m.cpGone}</Notice>;
    if (isHttpFailure(failure, 409, "not_claimable")) return <Notice tone="warning">{m.cpNotClaimable}</Notice>;
    return <LoadFailure error={preview.error} onRetry={preview.refetch} />;
  }
  if (preview.data === undefined) return <Skeleton label={m.cpLoading} lines={4} />;

  const data = preview.data;
  const submit = () => {
    if (uncertain) {
      commands.retry();
      return;
    }
    commands.submit({
      kind: "claim",
      release: { id: data.release.id, title: data.release.title },
      revision: data.revision,
      source: { id: data.source.id, title: detail.release.title },
      sourceRevision: data.source_revision,
      preview: data.token,
    });
  };
  return (
    <section className={styles.preview} aria-labelledby="claim-preview-title">
      <h3 id="claim-preview-title" className={styles.title} tabIndex={-1}>
        {m.cpTitle(data.release.title)}
      </h3>
      {data.items.length === 0 ? <p className={styles.empty}>{m.cpEmpty}</p> : <PreviewItems preview={data} detail={detail} />}
      <p className={styles.note}>{m.cpUndoable}</p>
      <div className={styles.submit}>
        <Button variant="primary" busy={pending} onClick={submit}>
          {pending ? m.cpClaiming : uncertain ? m.cpRetry : m.cpClaim(data.release.title)}
        </Button>
      </div>
    </section>
  );
}
