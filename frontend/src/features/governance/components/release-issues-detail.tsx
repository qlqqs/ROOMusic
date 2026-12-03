import { Link } from "@tanstack/react-router";
import { BadgeCheck, CirclePause, ExternalLink, FileX, Info, SearchX, Split, Tag, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { DataTable, IconLink, StatusTag, VisuallyHidden, type Column } from "../../../shared/ui";
import { albumArtistOf, Cover, evidenceFieldLabel, reasonCodeLabel } from "../../catalog";
import type { CorrectionShelvedIssueDTO, FieldIssueDTO, GroupingIssueDTO, IssueReviewDTO, MissingTrackDTO, MissingTracksIssueDTO, ReleaseIssuesDTO, ReviewableIssue, UnidentifiedIssueDTO } from "../api/decoders";
import { fieldIssueKindLabels } from "../labels";
import { ValueDistribution } from "./value-distribution";
import styles from "./release-issues-detail.module.css";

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
  | { issue: "grouping" | "missing_tracks" | "unidentified" | "correction_shelved"; basis: string; status: "open" | "reviewed"; review: IssueReviewDTO | null };

const none = (
  <>
    <span aria-hidden="true">—</span>
    <VisuallyHidden>没有</VisuallyHidden>
  </>
);

/** 核对状态：“已核对 · 用户名 · 时间”；有核对行但问题又是待处理，说明“核对之后情况变了”。 */
function ReviewState({ status, review, staleText }: { status: "open" | "reviewed"; review: IssueReviewDTO | null; staleText: string }) {
  if (review === null) return null;
  return (
    <p className={styles.review}>
      <StatusTag tone="accent" icon={<BadgeCheck size={12} />}>
        已核对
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
  const name = evidenceFieldLabel(field.field);
  if (field.track_id === undefined || field.track_id === null) return name;
  const place = [field.disc === null || field.disc === undefined ? null : `第 ${field.disc} 张`, field.position === null || field.position === undefined ? null : `第 ${field.position} 首`]
    .filter((part) => part !== null)
    .join("");
  const title = field.track_title === null || field.track_title === undefined ? "" : `《${field.track_title}》`;
  const where = `${place}${title}`;
  return where === "" ? `曲目的${name}` : `${where} · ${name}`;
}

function FieldsSection({ fields, renderFieldAction, renderReviewAction }: { fields: readonly FieldIssueDTO[] } & Omit<ReleaseIssuesDetailProps, "issues" | "headerActions">) {
  return (
    <section className={styles.section} aria-labelledby="issues-fields">
      <h3 id="issues-fields" tabIndex={-1} className={styles.sectionTitle}>
        <Tag size={16} aria-hidden="true" />
        需要核对的字段 <span className={styles.sectionCount}>{formatCount(fields.length)}</span>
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
                <span className={styles.value}>{field.value ?? none}</span>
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
                  <ReviewState status={field.status} review={field.review} staleText="核对后各曲目的值已更改" />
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

function GroupingSection({ grouping, renderReviewAction }: { grouping: GroupingIssueDTO } & Pick<ReleaseIssuesDetailProps, "renderReviewAction">) {
  return (
    <section className={styles.section} aria-labelledby="issues-grouping">
      <div className={styles.sectionHead}>
        <h3 id="issues-grouping" tabIndex={-1} className={styles.sectionTitle}>
          <Split size={16} aria-hidden="true" />
          同一目录的归组冲突
        </h3>
        {renderReviewAction?.({ issue: "grouping", basis: grouping.basis, status: grouping.status, review: grouping.review })}
      </div>
      <p className={styles.explain}>
        {`${grouping.reason_codes.map((code) => reasonCodeLabel(code)).join("；")}：此目录被拆分为多个发行。如果实际是同一张专辑，可以在专辑页使用“归入其他专辑”。`}
      </p>
      <ReviewState status={grouping.status} review={grouping.review} staleText="核对后涉及的文件已更改" />
      <div className={styles.facts}>
        <h4>涉及的文件</h4>
        <ul className={styles.paths}>
          {grouping.source_refs.map((ref) => (
            <li key={ref}>{ref}</li>
          ))}
        </ul>
        {grouping.siblings.length === 0 ? null : (
          <>
            <h4>同一目录的其他发行</h4>
            <ul className={styles.siblings}>
              {grouping.siblings.map((sibling) => (
                <li key={sibling.release_id}>
                  <Link to="/albums/$groupId" params={{ groupId: sibling.group_id }} search={{ release: sibling.release_id }}>
                    {sibling.title}
                  </Link>
                </li>
              ))}
            </ul>
          </>
        )}
        {grouping.truncated ? <p className={styles.note}>内容较多，此处只列出部分。</p> : null}
      </div>
    </section>
  );
}

function MissingTracksSection({ missing, renderReviewAction }: { missing: MissingTracksIssueDTO } & Pick<ReleaseIssuesDetailProps, "renderReviewAction">) {
  const columns: readonly Column<MissingTrackDTO>[] = [
    { id: "title", header: "曲目", rowHeader: true, cell: (track) => track.title },
    { id: "position", header: "碟与曲序", cell: (track) => `第 ${track.medium_position} 张 · ${track.position >= 1 ? `第 ${track.position} 首` : "曲号未知"}` },
    { id: "source", header: "文件", cell: (track) => track.source },
    { id: "seen", header: "最后一次看到", cell: (track) => formatDateTime(track.last_seen_at) },
    {
      id: "state",
      header: "状态",
      cell: (track) => (track.reviewed ? "已核对" : <strong className={styles.openTrack}>待处理</strong>),
    },
  ];
  return (
    <section className={styles.section} aria-labelledby="issues-missing">
      <div className={styles.sectionHead}>
        <h3 id="issues-missing" tabIndex={-1} className={styles.sectionTitle}>
          <FileX size={16} aria-hidden="true" />
          缺失的曲目 <span className={styles.sectionCount}>{formatCount(missing.count)} 首</span>
        </h3>
        {renderReviewAction?.({ issue: "missing_tracks", basis: missing.basis, status: missing.status, review: missing.review })}
      </div>
      <p className={styles.explain}>扫描时找不到这些文件。将文件放回原处并重新扫描即可恢复；不再需要时请标记为已核对。</p>
      <ReviewState status={missing.status} review={missing.review} staleText="核对后又有曲目缺失" />
      <DataTable caption="缺失的曲目" columns={columns} rows={missing.tracks} rowKey={(track) => track.id} />
      {missing.truncated ? <p className={styles.note}>只列出前 {formatCount(missing.tracks.length)} 首。</p> : null}
    </section>
  );
}

/** 查询方式的说法（后端原始值，认不出的原样显示）。 */
const matchMethods: Readonly<Record<string, string>> = {
  search: "按专辑名与艺人",
  barcode: "按条码",
  catalog_number: "按目录号",
  disc_id: "按光盘编号",
  tag_id: "按标签中的编号",
  isrc: "按 ISRC",
  acoustid: "按声纹",
};

function UnidentifiedSection({ issue, renderReviewAction, renderRecoveryAction }: { issue: UnidentifiedIssueDTO } & Pick<ReleaseIssuesDetailProps, "renderReviewAction" | "renderRecoveryAction">) {
  const method = issue.method === "" ? null : (matchMethods[issue.method] ?? issue.method);
  return (
    <section className={styles.section} aria-labelledby="issues-unidentified">
      <div className={styles.sectionHead}>
        <h3 id="issues-unidentified" tabIndex={-1} className={styles.sectionTitle}>
          <SearchX size={16} aria-hidden="true" />
          无法识别
        </h3>
        <span className={styles.sectionActions}>
          {renderRecoveryAction?.("unidentified")}
          {renderReviewAction?.({ issue: "unidentified", basis: issue.basis, status: issue.status, review: issue.review })}
        </span>
      </div>
      <p className={styles.explain}>
        {method === null ? "" : `已${method}查询，`}无法根据本地信息识别此专辑。请补充目录号、条码等本地线索后重新查询，或交给管家查证后指定外部编号；不需要外部信息时请标记为已核对。
      </p>
      <ReviewState status={issue.status} review={issue.review} staleText="核对后识别结论已更改" />
    </section>
  );
}

/** 修正失败的原因（错误码，认不出的原样显示）。 */
const correctionErrors: Readonly<Record<string, string>> = {
  output_limit: "回答超出长度上限",
  request_budget: "请求次数已用完",
  invalid_batch: "回答格式无效",
  invalid_row: "有一行格式无效",
};

function CorrectionShelvedSection({ issue, renderReviewAction, renderRecoveryAction }: { issue: CorrectionShelvedIssueDTO } & Pick<ReleaseIssuesDetailProps, "renderReviewAction" | "renderRecoveryAction">) {
  return (
    <section className={styles.section} aria-labelledby="issues-correction-shelved">
      <div className={styles.sectionHead}>
        <h3 id="issues-correction-shelved" tabIndex={-1} className={styles.sectionTitle}>
          <CirclePause size={16} aria-hidden="true" />
          修正搁置
        </h3>
        <span className={styles.sectionActions}>
          {renderRecoveryAction?.("correction_shelved")}
          {renderReviewAction?.({ issue: "correction_shelved", basis: issue.basis, status: issue.status, review: issue.review })}
        </span>
      </div>
      <p className={styles.explain}>模型多次修正此专辑的目录均未成功，已搁置；此专辑的其他问题照常列出。更换模型后重新修正，成功后此项将自动消失。</p>
      <ReviewState status={issue.status} review={issue.review} staleText="核对后又被搁置" />
      <ul className={styles.ledger} aria-label="搁置的目录">
        {issue.scopes.map((scope) => (
          <li key={scope.directory_key} className={styles.scopeRow}>
            <span className={styles.directory}>{scope.directory_key}</span>
            <span className={styles.note}>
              {[scope.last_error === null ? null : (correctionErrors[scope.last_error] ?? scope.last_error), `已尝试 ${formatCount(scope.attempts)} 次`, scope.model].filter((part) => part !== null).join(" · ")}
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
              <span className={styles.meta}>此发行已没有待处理的问题。</span>
            ) : (
              <>
                <VisuallyHidden>需要关注：{formatCount(release.attention_count)}。</VisuallyHidden>
                {openFields > 0 ? (
                  <StatusTag tone="accent" icon={<Tag size={12} />}>
                    字段 {formatCount(openFields)}
                  </StatusTag>
                ) : null}
                {issues.grouping?.status === "open" ? (
                  <StatusTag tone="accent" icon={<Split size={12} />}>
                    归组
                  </StatusTag>
                ) : null}
                {issues.missing_tracks?.status === "open" ? (
                  <StatusTag tone="accent" icon={<FileX size={12} />}>
                    缺失 {formatCount(issues.missing_tracks.count)} 首
                  </StatusTag>
                ) : null}
                {issues.unidentified?.status === "open" ? (
                  <StatusTag tone="accent" icon={<SearchX size={12} />}>
                    无法识别
                  </StatusTag>
                ) : null}
                {issues.correction_shelved?.status === "open" ? (
                  <StatusTag tone="accent" icon={<CirclePause size={12} />}>
                    修正搁置
                  </StatusTag>
                ) : null}
              </>
            )}
          </p>
        </div>
        <div className={styles.headActions}>
          <IconLink
            label="打开此专辑"
            icon={<ExternalLink size={16} />}
            renderLink={(props) => <Link to="/albums/$groupId" params={{ groupId: issues.group_id }} search={{ release: release.id }} {...props} />}
          />
          {headerActions}
        </div>
      </header>
      {empty ? <p>已没有问题。</p> : null}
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
