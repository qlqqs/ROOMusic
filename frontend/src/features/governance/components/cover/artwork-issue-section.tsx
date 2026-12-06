import { ImageOff } from "lucide-react";
import { useState, type ReactNode } from "react";
import { Button, Skeleton, useToast } from "../../../../shared/ui";
import type { ReleaseIssuesDTO } from "../../api/decoders";
import { useReleaseArtworkWrite, useReleaseAttachments } from "../../hooks/use-release-artwork";
import { useMessages } from "../../../../shared/i18n";
import { governanceMessages } from "../../messages";
import { ReviewState, type ReviewSubject } from "../release-issues-detail";
import detail from "../release-issues-detail.module.css";
import { CoverPicker } from "./cover-picker";
import { LOCAL_KEY, useLocalImage } from "./local-image";
import { attachmentKey, coverTiles } from "./tiles";
import styles from "./artwork-issue-section.module.css";

/**
 * 待处理详情里的“封面”一节：有附图未设封面时列出文件夹里的图片，选一张后“设为封面”（双击直接设定）；没有附图时说明外部来源也没补上。
 * 两种都可以上传本地图片，也都可以“不设封面”（核对）收尾。设定之后这一项消失，顶部提示带“撤销”。
 */
export function ArtworkIssueSection({ data, renderReviewAction }: { data: ReleaseIssuesDTO; renderReviewAction: (subject: ReviewSubject) => ReactNode }) {
  const m = useMessages(governanceMessages);
  const toast = useToast();
  const issue = data.artwork_unselected ?? data.artwork_missing;
  const kind = data.artwork_unselected !== null ? "artwork_unselected" : "artwork_missing";
  const open = issue !== null && issue.status === "open";
  const attachments = useReleaseAttachments(data.release_id, open && kind === "artwork_unselected");
  const write = useReleaseArtworkWrite(data.release_id);
  const [selected, setSelected] = useState<string | null>(null);
  const { local, take } = useLocalImage(
    false,
    (message) => toast.show({ key: `cover:${data.release_id}`, tone: "error", message }),
    () => setSelected(LOCAL_KEY),
  );
  if (issue === null) return null;
  const items = attachments.data?.items ?? [];
  const tiles = coverTiles(items, local?.tile ?? null);
  const submit = (key: string | null) => {
    if (key === null || write.isPending) return;
    // 版本号用附图列表读到的（更新）；没有附图时没读列表，用问题详情的。
    const revision = attachments.data?.revision ?? data.revision;
    if (key === LOCAL_KEY) {
      if (local !== null) write.mutate({ change: { kind: "upload", file: local.file }, revision });
      return;
    }
    const item = items.find((entry) => attachmentKey(entry) === key);
    if (item !== undefined) write.mutate({ change: { kind: "attachment", rootId: item.root_id, path: item.path }, revision });
  };
  const count = data.artwork_unselected?.attachments.length ?? 0;
  return (
    <section className={detail.section} aria-labelledby={`issues-artwork-${data.release_id}`}>
      <div className={detail.sectionHead}>
        <h3 id={`issues-artwork-${data.release_id}`} tabIndex={-1} className={detail.sectionTitle}>
          <ImageOff size={16} aria-hidden="true" />
          {m.riArtwork} <span className={detail.sectionCount}>{kind === "artwork_missing" ? m.coverNoImages : m.coverSectionCount(count)}</span>
        </h3>
        <span className={detail.sectionActions}>
          {open ? (
            <Button variant="primary" size="sm" disabled={selected === null} busy={write.isPending} onClick={() => submit(selected)}>
              {m.coverSet}
            </Button>
          ) : null}
          {renderReviewAction({ issue: kind, basis: issue.basis, status: issue.status, review: issue.review })}
        </span>
      </div>
      {kind === "artwork_missing" ? <p className={detail.explain}>{m.coverExternalNone}</p> : null}
      <ReviewState status={issue.status} review={issue.review} staleText={m.riStaleArtwork} />
      {open ? (
        <div className={styles.picker}>
          {attachments.isLoading ? (
            <Skeleton label={m.coverLoading} lines={2} />
          ) : (
            <CoverPicker tiles={tiles} selected={selected} current={null} onSelect={setSelected} onConfirm={submit} onFile={take} size="sm" />
          )}
        </div>
      ) : null}
    </section>
  );
}
