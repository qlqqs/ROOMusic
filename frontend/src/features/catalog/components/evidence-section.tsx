import { Check, ChevronRight, CircleCheck, Plus } from "lucide-react";
import { type ReactNode, useMemo } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Disclosure, useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { MusicBrainzNameDTO, ReleaseDetailDTO } from "../api/decoders";
import { externalSourceName } from "../format";
import { evidenceFieldLabel, layerReasonLabel } from "../labels";
import { type ConsistentItem, differenceKindLabel, digestProvenance, type DigestRow, type DigestSide, type FilledItem } from "../provenance-digest";
import { EvidenceSourceButton } from "./evidence-source";
import styles from "./evidence-section.module.css";
import { FieldLayerMark } from "./field-mark-tag";
import { messagesFor, punct, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

/** 采用外部写法的按钮由页面按角色给出（catalog 不发写请求）：names 是这一行能采用的写法，label 是按钮的读屏名与提示。 */
export type RenderAdoptNames = (context: { release: ReleaseDetailDTO; names: readonly MusicBrainzNameDTO[]; label: string }) => ReactNode;

/** “取值来历”折叠区块的 id：页头“需要关注”旁的入口据此展开它。 */
export const EVIDENCE_SECTION_ID = "release-evidence";

/** 一行能采用的 MusicBrainz 写法：字段相同、目标是这张专辑（专辑字段）或这一行的曲目。 */
function adoptableNames(release: ReleaseDetailDTO, row: DigestRow): MusicBrainzNameDTO[] {
  const tracks = new Set(row.trackIds);
  return release.musicbrainz_names.filter(
    (name) => name.can_adopt && name.field === row.field && (row.target === "release" ? name.target_type === "release" && name.target_id === release.id : name.target_type === "track" && tracks.has(name.target_id)),
  );
}

/** 外部一列的列头：只有一个来源时写来源名，否则写“外部资料”，各行再写来源。 */
function externalHeader(rows: readonly DigestRow[]): { title: string; mixed: boolean } {
  const m = messagesFor(catalogMessages);
  const sources = new Set(rows.flatMap((row) => (row.external === null ? [] : [row.external.source])));
  if (sources.size <= 1) return { title: externalSourceName([...sources][0]), mixed: false };
  return { title: m.externalInfo, mixed: true };
}

function rowLabel(row: DigestRow): string {
  const m = messagesFor(catalogMessages);
  return row.target === "track" ? m.trackField(evidenceFieldLabel(row.field)) : evidenceFieldLabel(row.field);
}

/** 曲目层合成的行，例子之外还有几首不同：小标签，差在哪写在悬停提示与读屏名里。 */
function ExtraTag({ row }: { row: DigestRow }) {
  const m = useMessages(catalogMessages);
  const text = m.moreDiffer(row.extra, row.differences.map(differenceKindLabel));
  const tip = useTooltip(text);
  return (
    <span className={styles.extra} data-tone="neutral" {...tip.triggerProps} tabIndex={0} role="note" aria-label={text}>
      <span aria-hidden="true">+{formatCount(row.extra)}</span>
      {tip.tooltip}
    </span>
  );
}

/**
 * 一边的值：固定三段——对勾位（页面正在显示的那一边是绿色圆圈对勾，另一边留空）、文字、来源标记与“另有几首”；
 * 按第一行顶部对齐，多行的值不会把标记挤进段落中间，两边的文字左缘在各行对齐。
 */
function Value({ side, prefix, extra, note }: { side: DigestSide | null; prefix: string; extra?: ReactNode; note?: ReactNode }) {
  const m = useMessages(catalogMessages);
  return (
    <span className={styles.value} data-shown={side?.shown === true ? "" : undefined}>
      <span className={styles.mark} aria-hidden="true">
        {side?.shown === true ? <CircleCheck size={15} /> : null}
      </span>
      <span className={styles.text}>
        <VisuallyHidden>{prefix}{punct().colon}</VisuallyHidden>
        {side === null ? (
          <>
            <span className={styles.empty} aria-hidden="true">—</span>
            {note ?? <VisuallyHidden>{m.noValue}</VisuallyHidden>}
          </>
        ) : (
          side.text
        )}
        {side?.shown === true ? <VisuallyHidden>{m.shownOnPage}</VisuallyHidden> : null}
      </span>
      <span className={styles.meta}>
        {side === null || side.layer === "external" || side.layer === "scan" ? null : <FieldLayerMark layer={{ layer: side.layer, source: side.source }} />}
        {extra}
      </span>
    </span>
  );
}

function CompareRow({ release, row, isAdmin, mixed, renderAdopt }: { release: ReleaseDetailDTO; row: DigestRow; isAdmin: boolean; mixed: boolean; renderAdopt: RenderAdoptNames | undefined }) {
  const m = useMessages(catalogMessages);
  const names = isAdmin && renderAdopt !== undefined ? adoptableNames(release, row) : [];
  const externalName = externalSourceName(row.external?.source);
  const adoptLabel = row.target === "track" && row.count > 1 ? m.adoptAll(row.count, externalName) : m.adopt(externalName);
  const rejected = row.local === null && row.rejected !== undefined ? <span className={styles.rejected} data-tone="accent">{layerReasonLabel(row.rejected)}</span> : null;
  return (
    <li className={styles.row}>
      <span className={styles.field}>
        {rowLabel(row)}
        {row.target === "track" ? <span className={styles.count} data-tone="count">{m.tracks(row.count)}</span> : null}
      </span>
      <Value
        side={row.local}
        prefix={m.local}
        note={rejected}
        extra={row.extra > 0 ? <ExtraTag row={row} /> : null}
      />
      <span className={styles.adopt}>{names.length > 0 && renderAdopt !== undefined ? renderAdopt({ release, names, label: adoptLabel }) : null}</span>
      <Value
        side={row.external}
        prefix={externalName}
        extra={
          <>
            {mixed && row.external !== null ? <span className={styles.source}>{externalName}</span> : null}
            {isAdmin ? (
              <span className={styles.sourceButton}>
                <EvidenceSourceButton releaseId={release.id} field={row.field} trackId={row.trackIds[0]} />
              </span>
            ) : null}
          </>
        }
      />
    </li>
  );
}

function FilledChip({ item }: { item: FilledItem }) {
  const m = useMessages(catalogMessages);
  const text = item.target === "track" ? m.filledTracks(item.count, externalSourceName(item.source)) : m.filledValue(item.text, externalSourceName(item.source));
  const tip = useTooltip(text);
  const name = evidenceFieldLabel(item.field);
  return (
    <li className={styles.chip} data-tone="neutral" tabIndex={0} aria-label={punct().labelValue(name, text)} {...tip.triggerProps}>
      <span aria-hidden="true">
        {name}
        {item.target === "track" ? <span className={styles.chipCount}>{formatCount(item.count)}</span> : null}
      </span>
      {tip.tooltip}
    </li>
  );
}

/** “N 项一致”：靠左的一行可展开文字，展开后两列列出一致的字段（曲目字段带首数）。 */
function ConsistentFields({ count, items }: { count: number; items: readonly ConsistentItem[] }) {
  const m = useMessages(catalogMessages);
  return (
    <details className={styles.same}>
      <summary className={styles.sameSummary}>
        <ChevronRight className={styles.sameChevron} size={14} aria-hidden="true" />
        <Check size={13} aria-hidden="true" />
        {m.sameCount(count)}
      </summary>
      <ul className={styles.sameList} aria-label={m.sameFields}>
        {items.map((item) => (
          <li key={item.key}>
            {evidenceFieldLabel(item.field)}
            {item.target === "track" ? <span className={styles.chipCount}>{m.tracks(item.count)}</span> : null}
          </li>
        ))}
      </ul>
    </details>
  );
}

/**
 * 详情底部折叠的“取值来历”：只列需要看的字段，按“本地 / 外部资料”左右对照（列头只写一次）。
 * - 列出：本地与外部资料显示不同的、本地值被拒用的、人工或模型改过的；曲目层同一字段合成一行，写曲目数，不逐首列出。
 * - 两边只写值，不逐字标差异；页面正在显示的那一边前面是绿色圆圈对勾、文字用主色，另一边用次要色。
 * - 管理员：中间是“采用外部写法”（按钮由页面给出），外部一边末尾是出处（按需读取逐层依据）。
 * - 底部：外部补上的字段（本地没有值），以及可展开的“N 项一致”。
 * 所有登录用户都能读；非管理员没有采用与出处。换版本时（key）回到折叠。
 */
export function EvidenceSection({ release, isAdmin, renderAdopt }: { release: ReleaseDetailDTO; isAdmin: boolean; renderAdopt?: RenderAdoptNames | undefined }) {
  const m = useMessages(catalogMessages);
  const digest = useMemo(() => digestProvenance(release.provenance), [release.provenance]);
  const { rows, filled, consistent, consistentItems } = digest;
  const header = externalHeader(rows);
  const filledSources = new Set(filled.map((item) => item.source));
  const filledTitle = filledSources.size === 1 ? m.filledBy(externalSourceName([...filledSources][0])) : m.filledByExternal;
  const detail = rows.length === 0 ? (release.provenance.length === 0 ? undefined : m.allSame) : m.differCount(rows.length);
  return (
    <Disclosure id={EVIDENCE_SECTION_ID} title={m.provenance} {...(detail === undefined ? {} : { detail })}>
      {release.provenance.length === 0 ? (
        <p className={styles.note}>{m.noProvenance}</p>
      ) : (
        <div className={styles.body}>
          {rows.length === 0 ? null : (
            <div className={styles.compare}>
              <div className={styles.head} aria-hidden="true">
                <span />
                <span>{m.local}</span>
                <span />
                <span>{header.title}</span>
              </div>
              <ul className={styles.rows} aria-label={m.differentFields}>
                {rows.map((row) => (
                  <CompareRow key={row.key} release={release} row={row} isAdmin={isAdmin} mixed={header.mixed} renderAdopt={renderAdopt} />
                ))}
              </ul>
            </div>
          )}
          {filled.length === 0 && consistent === 0 ? null : (
            <div className={styles.foot}>
              {filled.length === 0 ? null : (
                <div className={styles.filled}>
                  <span className={styles.footLabel}>
                    <Plus size={14} aria-hidden="true" />
                    {filledTitle}
                  </span>
                  <ul className={styles.chips} aria-label={filledTitle}>
                    {filled.map((item) => (
                      <FilledChip key={item.key} item={item} />
                    ))}
                  </ul>
                </div>
              )}
              {consistent === 0 ? null : <ConsistentFields count={consistent} items={consistentItems} />}
            </div>
          )}
        </div>
      )}
    </Disclosure>
  );
}
