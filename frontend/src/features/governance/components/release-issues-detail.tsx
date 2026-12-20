import { Link } from "@tanstack/react-router";
import { BadgeCheck, CirclePause, ExternalLink, FileX, Info, SearchX, Split, Tag, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { type Column, DataTable, IconLink, PathList, StatusTag, VisuallyHidden } from "../../../shared/ui";
import { albumArtistOf, Cover, evidenceFieldLabel, reasonCodeLabel } from "../../catalog";
import type { CorrectionShelvedIssueDTO, FieldIssueDTO, GroupingIssueDTO, IssueReviewDTO, MissingTrackDTO, MissingTracksIssueDTO, ReleaseIssuesDTO, ReviewableIssue, UnidentifiedIssueDTO } from "../api/decoders";
import { fieldIssueKindLabels } from "../labels";
import { ValueDistribution } from "./value-distribution";
import styles from "./release-issues-detail.module.css";
import { ReleaseLinkList } from "./release-link-list";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type ReleaseIssuesDetailProps = {
  issues: ReleaseIssuesDTO;
  /** 每个字段行尾的编辑操作（打开编辑并定位到这个字段），可以核对的字段排在核对操作之后：由调用方提供，这个组件只负责呈现问题。 */
  renderFieldAction?: ((field: FieldIssueDTO) => ReactNode) | undefined;
  /** 可以核对的字段与归组、缺失曲目两节的核对操作。 */
  renderReviewAction?: ((issue: ReviewSubject) => ReactNode) | undefined;
  /** 头部右侧的操作（打开专辑、编辑发行信息）。 */
  headerActions?: ReactNode;
  /** 识别不了、修正搁置两节的处理操作（重新查询、重新修正），排在核对操作之前。 */
  renderRecoveryAction?: ((issue: "unidentified" | "correction_shelved") => ReactNode) | undefined;
};

/** 可以核对的一条问题：一个字段条目（核对键见 reviewIssueLabel）或者整节（归组冲突、缺失曲目）。 */
export type ReviewSubject =
  | { issue: ReviewableIssue; basis: string; status: "open" | "reviewed"; review: IssueReviewDTO | null; value: string | null }
  | { issue: "grouping" | "missing_tracks" | "unidentified" | "correction_shelved" | "artwork_unselected" | "artwork_missing"; basis: string; status: "open" | "reviewed"; review: IssueReviewDTO | null };

function NoneValue() {
  const m = useMessages(governanceMessages);
  return (
    <>
      <span aria-hidden="true">—</span>
      <VisuallyHidden>{m.riNone}</VisuallyHidden>
    </>
  );
}

/** 核对状态：“已核对 · 用户名 · 时间”；有核对行但问题又是待处理，说明“核对之后情况变了”。 */
export function ReviewState({ status, review, staleText }: { status: "open" | "reviewed"; review: IssueReviewDTO | null; staleText: string }) {
  const m = useMessages(governanceMessages);
  if (review === null) return null;
  return (
    <p className={styles.review}>
      <StatusTag tone="accent" icon={<BadgeCheck size={12} />}>
        {m.riReviewed}
      </StatusTag>{" "}
      <span>
        {review.reviewer.username} · {formatDateTime(review.reviewed_at)}
      </span>
      {status === "open" ? (
        <span className={styles.stale}>
          <TriangleAlert size={14} aria-hidden="true" /> {staleText}
        </span>
      ) : null}
    </p>
  );
}

/** 字段名；曲目字段写“第 1 张第 3 首《曲名》· 标题”，让人知道是哪一首。 */
function fieldNameOf(field: FieldIssueDTO): string {
  const m = messagesFor(governanceMessages);
  const name = evidenceFieldLabel(field.field);
  if (field.track_id === undefined || field.track_id === null) return name;
  const place = [field.disc === null || field.disc === undefined ? null : m.riPlaceDisc(field.disc), field.position === null || field.position === undefined ? null : m.riPlaceTrack(field.position)]
    .filter((part) => part !== null)
    .join(m.placeJoin === "" ? "" : ", ");
  const title = field.track_title === null || field.track_title === undefined ? "" : m.work(field.track_title);
  const where = [place, title].filter((part) => part !== "").join(m.placeJoin);
  return where === "" ? m.riTrackField(name) : m.riWhereField(where, name);
}

export function FieldsSection({ fields, renderFieldAction, renderReviewAction }: { fields: readonly FieldIssueDTO[] } & Omit<ReleaseIssuesDetailProps, "issues" | "headerActions">) {
  const m = useMessages(governanceMessages);
  return (
    <section className={styles.section} aria-labelledby="issues-fields">
      <h3 id="issues-fields" tabIndex={-1} className={styles.sectionTitle}>
        <Tag size={16} aria-hidden="true" />
        {m.riFieldsTitle} <span className={styles.sectionCount}>{formatCount(fields.length)}</span>
      </h3>
      <ul className={styles.ledger}>
        {fields.map((field) => (
          <li key={field.issue ?? `${field.track_id ?? ""}:${field.field}`} className={styles.ledgerRow}>
            <div className={styles.fieldMain}>
              <div className={styles.fieldHead}>
                <span className={styles.fieldName}>{fieldNameOf(field)}</span>
                {field.kind === undefined ? null : <StatusTag tone="outline">{fieldIssueKindLabels[field.kind] ?? field.kind}</StatusTag>}
              </div>
              <div className={styles.fieldValue}>
                <span className={styles.value}>{field.value ?? <NoneValue />}</span>
                {/* 原因码与种类相同时（如模型修正未通过核对）标签已经说明，不再重复。 */}
                {field.reason_code === null || field.reason_code === field.kind ? null : (
                  <span className={styles.reason}>
                    <Info size={13} aria-hidden="true" />
                    {reasonCodeLabel(field.reason_code)}
                  </span>
                )}
              </div>
              <ValueDistribution values={field.candidates} counts={field.candidate_track_counts} />
            </div>
            <div className={styles.fieldAction}>
              {field.reviewable && field.basis !== null ? (
                <>
                  <ReviewState status={field.status} review={field.review} staleText={m.riStaleFields} />
                  {renderReviewAction?.({ issue: field.issue ?? (field.field as ReviewableIssue), basis: field.basis, status: field.status, review: field.review, value: field.value })}
                </>
              ) : null}
              {renderFieldAction?.(field)}
            </div>
          </li>
        ))}
      </ul>
    </section>
  );
}

export function GroupingSection({ grouping, renderReviewAction }: { grouping: GroupingIssueDTO } & Pick<ReleaseIssuesDetailProps, "renderReviewAction">) {
  const m = useMessages(governanceMessages);
  return (
    <section className={styles.section} aria-labelledby="issues-grouping">
      <div className={styles.sectionHead}>
        <h3 id="issues-grouping" tabIndex={-1} className={styles.sectionTitle}>
          <Split size={16} aria-hidden="true" />
          {m.riGroupingTitle}
        </h3>
        {renderReviewAction?.({ issue: "grouping", basis: grouping.basis, status: grouping.status, review: grouping.review })}
      </div>
      <p className={styles.explain}>
        {m.riGroupingExplain(grouping.reason_codes.map((code) => reasonCodeLabel(code)).join(m.itemJoin))}
      </p>
      <ReviewState status={grouping.status} review={grouping.review} staleText={m.riStaleGrouping} />
      <div className={styles.facts}>
        <h4>{m.riFilesInvolved}</h4>
        <PathList paths={grouping.source_refs} label={m.riFilesInvolved} />
        {grouping.siblings.length === 0 ? null : (
          <>
            <h4>{m.riSiblings}</h4>
            <ReleaseLinkList
              label={m.riSiblings}
              items={grouping.siblings.map((sibling) => ({ releaseId: sibling.release_id, groupId: sibling.group_id, title: sibling.title, visible: true }))}
            />
          </>
        )}
        {grouping.truncated ? <p className={styles.note}>{m.riTruncated}</p> : null}
      </div>
    </section>
  );
}

export function MissingTracksSection({ missing, renderReviewAction }: { missing: MissingTracksIssueDTO } & Pick<ReleaseIssuesDetailProps, "renderReviewAction">) {
  const m = useMessages(governanceMessages);
  const columns: readonly Column<MissingTrackDTO>[] = [
    { id: "title", header: m.riColTrack, rowHeader: true, cell: (track) => track.title },
    { id: "position", header: m.riColPosition, cell: (track) => m.riMissingPosition(track.medium_position, track.position >= 1 ? m.riPlaceTrack(track.position) : m.riUnknownPosition) },
    { id: "source", header: m.riColFile, cell: (track) => <code className={styles.path}>{track.source}</code> },
    { id: "seen", header: m.riColSeen, cell: (track) => formatDateTime(track.last_seen_at) },
    {
      id: "state",
      header: m.riColState,
      cell: (track) => (track.reviewed ? m.riReviewed : <strong className={styles.openTrack}>{m.riOpen}</strong>),
    },
  ];
  return (
    <section className={styles.section} aria-labelledby="issues-missing">
      <div className={styles.sectionHead}>
        <h3 id="issues-missing" tabIndex={-1} className={styles.sectionTitle}>
          <FileX size={16} aria-hidden="true" />
          {m.riMissingTitle} <span className={styles.sectionCount}>{m.riTracksCount(formatCount(missing.count))}</span>
        </h3>
        {renderReviewAction?.({ issue: "missing_tracks", basis: missing.basis, status: missing.status, review: missing.review })}
      </div>
      <p className={styles.explain}>{m.riMissingExplain}</p>
      <ReviewState status={missing.status} review={missing.review} staleText={m.riStaleMissing} />
      <DataTable caption={m.riMissingTitle} columns={columns} rows={missing.tracks} rowKey={(track) => track.id} />
      {missing.truncated ? <p className={styles.note}>{m.riShownFirst(formatCount(missing.tracks.length))}</p> : null}
    </section>
  );
}

/** 查询方式的说法（后端原始值，认不出的原样显示）。 */
const matchMethods: Readonly<Record<string, string>> = {
  get search() { return messagesFor(governanceMessages).mmSearch; },
  get barcode() { return messagesFor(governanceMessages).mmBarcode; },
  get catalog_number() { return messagesFor(governanceMessages).mmCatalog; },
  get disc_id() { return messagesFor(governanceMessages).mmDiscId; },
  get tag_id() { return messagesFor(governanceMessages).mmTagId; },
  get isrc() { return messagesFor(governanceMessages).mmIsrc; },
  get acoustid() { return messagesFor(governanceMessages).mmAcoustid; },
};

export function UnidentifiedSection({ issue, renderReviewAction, renderRecoveryAction }: { issue: UnidentifiedIssueDTO } & Pick<ReleaseIssuesDetailProps, "renderReviewAction" | "renderRecoveryAction">) {
  const m = useMessages(governanceMessages);
  const method = issue.method === "" ? null : (matchMethods[issue.method] ?? issue.method);
  return (
    <section className={styles.section} aria-labelledby="issues-unidentified">
      <div className={styles.sectionHead}>
        <h3 id="issues-unidentified" tabIndex={-1} className={styles.sectionTitle}>
          <SearchX size={16} aria-hidden="true" />
          {m.riUnidentified}
        </h3>
        <span className={styles.sectionActions}>
          {renderRecoveryAction?.("unidentified")}
          {renderReviewAction?.({ issue: "unidentified", basis: issue.basis, status: issue.status, review: issue.review })}
        </span>
      </div>
      <p className={styles.explain}>
        {m.riUnidentifiedExplain(method)}
      </p>
      <ReviewState status={issue.status} review={issue.review} staleText={m.riStaleUnidentified} />
    </section>
  );
}

/** 修正失败的原因（错误码，认不出的原样显示）。 */
const correctionErrors: Readonly<Record<string, string>> = {
  get output_limit() { return messagesFor(governanceMessages).ceOutputLimit; },
  get request_budget() { return messagesFor(governanceMessages).ceRequestBudget; },
  get invalid_batch() { return messagesFor(governanceMessages).ceInvalidBatch; },
  get invalid_row() { return messagesFor(governanceMessages).ceInvalidRow; },
  get request_rejected() { return messagesFor(governanceMessages).ceRequestRejected; },
};

export function CorrectionShelvedSection({ issue, renderReviewAction, renderRecoveryAction }: { issue: CorrectionShelvedIssueDTO } & Pick<ReleaseIssuesDetailProps, "renderReviewAction" | "renderRecoveryAction">) {
  const m = useMessages(governanceMessages);
  return (
    <section className={styles.section} aria-labelledby="issues-correction-shelved">
      <div className={styles.sectionHead}>
        <h3 id="issues-correction-shelved" tabIndex={-1} className={styles.sectionTitle}>
          <CirclePause size={16} aria-hidden="true" />
          {m.riShelved}
        </h3>
        <span className={styles.sectionActions}>
          {renderRecoveryAction?.("correction_shelved")}
          {renderReviewAction?.({ issue: "correction_shelved", basis: issue.basis, status: issue.status, review: issue.review })}
        </span>
      </div>
      <p className={styles.explain}>{m.riShelvedExplain}</p>
      <ReviewState status={issue.status} review={issue.review} staleText={m.riStaleShelved} />
      <ul className={styles.ledger} aria-label={m.riShelvedFolders}>
        {issue.scopes.map((scope) => (
          <li key={scope.directory_key} className={styles.scopeRow}>
            <span className={styles.directory}>{scope.directory_key}</span>
            <span className={styles.note}>
              {[scope.last_error === null ? null : (correctionErrors[scope.last_error] ?? scope.last_error), m.riAttempts(formatCount(scope.attempts)), scope.model].filter((part) => part !== null).join(" · ")}
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}

/**
 * 一个版本的问题：头部是专辑名与“需要关注”，然后逐节列出拿不准的字段、同一目录的归组冲突与缺失的曲目（没有的节不出现）。
 * 各节的标题可以被程序聚焦（tabIndex=-1，不进 Tab 顺序）：核对之后按钮换掉时焦点落在这里。
 * 都没有时说明“这个版本已经没有待处理的问题”（处理完之后版本仍保持选中，页面不跳走）。
 */
export function ReleaseIssuesDetail({ issues, renderFieldAction, renderReviewAction, renderRecoveryAction, headerActions }: ReleaseIssuesDetailProps) {
  const m = useMessages(governanceMessages);
  const { release } = issues;
  const empty = issues.fields.length === 0 && issues.grouping === null && issues.missing_tracks === null && issues.unidentified === null && issues.correction_shelved === null;
  const openFields = issues.fields.filter((field) => field.status === "open").length;
  return (
    <article className={styles.detail} aria-labelledby="issues-detail-title">
      <header className={styles.header}>
        <div className={styles.cover}>
          <Cover artwork={release.artwork} title={release.title} variant="card" />
        </div>
        <div className={styles.headText}>
          <h2 id="issues-detail-title" className={styles.title}>
            {release.title}
          </h2>
          <p className={styles.meta}>
            {albumArtistOf(release)}
            {issues.edition === null ? null : (
              <>
                {" "}
                <span className={styles.edition} data-tone="neutral">{issues.edition}</span>
              </>
            )}
          </p>
          <p className={styles.tags}>
            {release.attention_count === 0 ? (
              <span className={styles.meta}>{m.riNoIssues}</span>
            ) : (
              <>
                <VisuallyHidden>{m.riAttention(formatCount(release.attention_count))}</VisuallyHidden>
                {openFields > 0 ? (
                  <StatusTag tone="accent" icon={<Tag size={12} />}>
                    {m.riFieldsTag(formatCount(openFields))}
                  </StatusTag>
                ) : null}
                {issues.grouping?.status === "open" ? (
                  <StatusTag tone="accent" icon={<Split size={12} />}>
                    {m.riGrouping}
                  </StatusTag>
                ) : null}
                {issues.missing_tracks?.status === "open" ? (
                  <StatusTag tone="accent" icon={<FileX size={12} />}>
                    {m.riMissingTag(formatCount(issues.missing_tracks.count))}
                  </StatusTag>
                ) : null}
                {issues.unidentified?.status === "open" ? (
                  <StatusTag tone="accent" icon={<SearchX size={12} />}>
                    {m.riUnidentified}
                  </StatusTag>
                ) : null}
                {issues.correction_shelved?.status === "open" ? (
                  <StatusTag tone="accent" icon={<CirclePause size={12} />}>
                    {m.riShelved}
                  </StatusTag>
                ) : null}
              </>
            )}
          </p>
        </div>
        <div className={styles.headActions}>
          <IconLink
            label={m.riOpenAlbum}
            icon={<ExternalLink size={16} />}
            renderLink={(props) => <Link to="/albums/$groupId" params={{ groupId: issues.group_id }} search={{ release: release.id }} {...props} />}
          />
          {headerActions}
        </div>
      </header>
      {empty ? <p>{m.riEmpty}</p> : null}
      {issues.fields.length === 0 ? null : <FieldsSection fields={issues.fields} renderFieldAction={renderFieldAction} renderReviewAction={renderReviewAction} />}
      {issues.grouping === null ? null : <GroupingSection grouping={issues.grouping} renderReviewAction={renderReviewAction} />}
      {issues.missing_tracks === null ? null : <MissingTracksSection missing={issues.missing_tracks} renderReviewAction={renderReviewAction} />}
      {issues.unidentified === null ? null : <UnidentifiedSection issue={issues.unidentified} renderReviewAction={renderReviewAction} renderRecoveryAction={renderRecoveryAction} />}
      {issues.correction_shelved === null ? null : (
        <CorrectionShelvedSection issue={issues.correction_shelved} renderReviewAction={renderReviewAction} renderRecoveryAction={renderRecoveryAction} />
      )}
    </article>
  );
}
