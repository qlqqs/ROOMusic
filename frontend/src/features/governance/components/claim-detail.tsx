import { Link } from "@tanstack/react-router";
import { ArrowRight, BadgeCheck, Disc3, FolderOpen, PencilLine } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { DataTable, VisuallyHidden, type Column } from "../../../shared/ui";
import type { ClaimDetailDTO } from "../api/decoders";
import { intentText, locationText } from "../claim-text";
import type { ReleaseCommands } from "../hooks/use-release-commands";
import type { FieldJSON } from "../../catalog/api/decoders";
import { displayValue, releaseFieldLabel, reviewIssueLabel } from "../labels";
import { ClaimPreview } from "./claim-preview";
import { ClaimTargetPicker } from "./claim-target-picker";
import styles from "./claim-detail.module.css";

type Correction = ClaimDetailDTO["corrections"][number];
type Review = ClaimDetailDTO["reviews"][number];

function CorrectionsSection({ corrections }: { corrections: readonly Correction[] }) {
  return (
    <section className={styles.section} aria-labelledby="claim-corrections">
      <h3 id="claim-corrections" tabIndex={-1} className={styles.sectionTitle}>
        <PencilLine size={16} aria-hidden="true" />
        字段修正 <span className={styles.sectionCount}>{formatCount(corrections.length)} 项</span>
      </h3>
      <ul className={styles.ledger} aria-label="旧发行上的字段修正">
        {corrections.map((item) => (
          <li key={item.field} className={styles.ledgerRow}>
            <span className={styles.ledgerKey}>{releaseFieldLabel(item.field)}</span>
            <span className={styles.change}>
              <span className={styles.old}>
                <VisuallyHidden>扫描值：</VisuallyHidden>
                {displayValue(item.scan_value as FieldJSON | null, item.field)}
              </span>
              <ArrowRight size={13} aria-hidden="true" className={styles.arrow} />
              <span className={styles.new}>
                <VisuallyHidden>你修改为：</VisuallyHidden>
                {intentText(item.correction, item.field)}
              </span>
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}

function AlbumSection({ detail }: { detail: ClaimDetailDTO }) {
  if (detail.album === null && detail.default_of.length === 0) return null;
  return (
    <section className={styles.section} aria-labelledby="claim-album">
      <h3 id="claim-album" tabIndex={-1} className={styles.sectionTitle}>
        <Disc3 size={16} aria-hidden="true" />
        所在的专辑
      </h3>
      {detail.album === null ? null : (
        <>
          <p className={styles.explain}>此发行与另外 {formatCount(detail.album.other_release_count)} 个发行同属专辑《{detail.album.title}》。</p>
          {detail.siblings.length === 0 ? null : (
            <ul className={styles.bullets}>
              {detail.siblings.map((sibling) => (
                <li key={sibling.id}>
                  {sibling.visible ? (
                    <Link to="/albums/$groupId" params={{ groupId: detail.album?.id ?? "" }} search={{ release: sibling.id }}>
                      {sibling.title}
                    </Link>
                  ) : (
                    <>
                      {sibling.title} <span className={styles.hidden}>（已不可见）</span>
                    </>
                  )}
                </li>
              ))}
            </ul>
          )}
        </>
      )}
      {detail.default_of.map((album) => (
        <p key={album.id} className={styles.explain}>
          此发行是专辑《{album.title}》的默认发行。
        </p>
      ))}
    </section>
  );
}

function ReviewsSection({ reviews }: { reviews: readonly Review[] }) {
  const columns: readonly Column<Review>[] = [
    { id: "issue", header: "问题", rowHeader: true, cell: (item) => reviewIssueLabel(item.issue) },
    { id: "reviewer", header: "核对人", cell: (item) => (item.reviewer.username === "" ? "（用户已不存在）" : item.reviewer.username) },
    { id: "time", header: "核对时间", cell: (item) => formatDateTime(item.reviewed_at) },
  ];
  return (
    <section className={styles.section} aria-labelledby="claim-reviews">
      <h3 id="claim-reviews" tabIndex={-1} className={styles.sectionTitle}>
        <BadgeCheck size={16} aria-hidden="true" />
        问题核对 <span className={styles.sectionCount}>{formatCount(reviews.length)} 项</span>
      </h3>
      <DataTable caption="旧发行上的问题核对" columns={columns} rows={reviews} rowKey={(item) => item.issue} />
    </section>
  );
}

type ClaimDetailProps = {
  detail: ClaimDetailDTO;
  /** 选中的新版本（地址里的 target）。 */
  targetId: string | undefined;
  onSelectTarget: (releaseId: string) => void;
  commands: ReleaseCommands;
};

/**
 * 一个待认领的旧版本：头部是它的名字（有修正时是修正后的，管理员认得出）、位置与最后一次看到的时间；然后分节列出它留着的修改
 * （字段修正、所在的专辑与默认版本、问题核对，没有的节不出现）；最后是选择接替它的新版本（推荐与搜索）和认领的预览。
 * 各节的标题可以被程序聚焦（tabIndex=-1，不进 Tab 顺序）。
 */
export function ClaimDetail({ detail, targetId, onSelectTarget, commands }: ClaimDetailProps) {
  const pending = commands.state.status === "pending" && commands.state.command.kind === "claim";
  const { release } = detail;
  return (
    <article className={styles.detail} aria-labelledby="claim-detail-title">
      <header className={styles.header}>
        <span className={styles.gone} aria-hidden="true">
          <Disc3 size={26} strokeWidth={1.25} />
        </span>
        <div className={styles.headText}>
          <h2 id="claim-detail-title" className={styles.title}>
            {release.title}
          </h2>
          <p className={styles.meta}>
            {release.artist}
            {release.edition === null ? null : (
              <>
                {" "}
                <span className={styles.edition} data-tone="neutral">{release.edition}</span>
              </>
            )}
          </p>
          <p className={styles.where}>
            <FolderOpen size={13} aria-hidden="true" />
            <span>
              扫描时未找到其音乐文件，最后一次于 {formatDateTime(detail.last_seen_at)} 在 {locationText(detail.location)} 发现。
            </span>
          </p>
        </div>
      </header>
      <p className={styles.explain}>
        你在此旧发行上所做的修改目前不再生效，以下是其保留的修改。
      </p>
      {detail.corrections.length === 0 ? null : <CorrectionsSection corrections={detail.corrections} />}
      <AlbumSection detail={detail} />
      {detail.reviews.length === 0 ? null : <ReviewsSection reviews={detail.reviews} />}
      <section className={styles.section} aria-labelledby="claim-target">
        <h3 id="claim-target" tabIndex={-1} className={styles.sectionTitle}>
          选择取代它的发行
        </h3>
        <p className={styles.explain}>旧发行上的修改将迁移到你选择的发行，新发行已有的修改不会被覆盖。</p>
        <fieldset className={styles.pickerLock} disabled={pending}>
          <ClaimTargetPicker suggestions={detail.suggestions} selectedId={targetId} onSelect={onSelectTarget} />
        </fieldset>
        <ClaimPreview detail={detail} targetId={targetId} commands={commands} />
      </section>
    </article>
  );
}
