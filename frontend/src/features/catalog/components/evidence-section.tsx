import { useId, useState, type ReactNode } from "react";
import { formatDuration } from "../../../shared/lib/duration";
import { formatCount } from "../../../shared/lib/number";
import { Button, DataTable, Disclosure, FailureNotice, Notice, Skeleton, type Column } from "../../../shared/ui";
import type { FieldJSON, FieldProvenanceDTO, ReleaseDetailDTO, ReleaseEvidenceDTO, ReleaseFieldEvidenceDTO, ReleaseGroupingEvidenceDTO } from "../api/decoders";
import { externalSourceName, formatAlbumTypes, formatReleaseDate, mediaText, regionName } from "../format";
import { useReleaseEvidence } from "../hooks/use-release-evidence";
import {
  candidateKindLabel,
  confidenceLabel,
  creditRoleLabel,
  evidenceFieldLabel,
  evidenceSourceLabel,
  fieldLayerName,
  layerReasonLabel,
  reasonCodeLabel,
} from "../labels";
import styles from "./evidence-section.module.css";
import { FieldLayerMark } from "./field-mark-tag";

const none = "—";

function isRecord(value: FieldJSON): value is { [key: string]: FieldJSON } {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

/** 一个取值的文字：值按统一 JSON 编码给出，这里按字段写成页面上的样子。人工清空写“（已清空）”。 */
export function fieldValueText(field: string, value: FieldJSON): string {
  if (value === null) return "（已清空）";
  if (typeof value === "boolean") return value ? "是" : "否";
  if (typeof value === "number") return field === "duration_ms" ? formatDuration(value / 1000) : String(value);
  if (typeof value === "string") {
    if (value.trim() === "") return none;
    if (field === "media_type" || field === "source_type") return mediaText(value);
    if (field === "release_date" || field === "first_release_date") return formatReleaseDate(value);
    if (field === "country") return regionName(value);
    if (field === "lyrics") return `歌词（${formatCount(value.split("\n").filter((line) => line.trim() !== "").length)} 行）`;
    return value;
  }
  if (Array.isArray(value)) {
    if (value.length === 0) return none;
    if (value.every((item) => typeof item === "string")) {
      const items = value as string[];
      return field === "album_types" ? formatAlbumTypes(items) : items.join("、");
    }
    return value
      .map((item) => {
        if (!isRecord(item)) return fieldValueText(field, item);
        if (typeof item.name === "string") return typeof item.role === "string" ? `${creditRoleLabel(item.role)}：${item.name}` : item.name;
        if (typeof item.title === "string") return item.title;
        return JSON.stringify(item);
      })
      .join("；");
  }
  if (typeof value.ref === "string") return "封面图片";
  return JSON.stringify(value);
}

/** 层的名字；外部层写来源名（MusicBrainz）。 */
function layerText(layer: string, source: string | undefined): string {
  return layer === "external" ? externalSourceName(source) : fieldLayerName(layer);
}

function FieldCell({ row }: { row: Pick<FieldProvenanceDTO, "field" | "layer" | "source"> }) {
  return (
    <span className={styles.fieldCell}>
      {evidenceFieldLabel(row.field)}
      <FieldLayerMark layer={{ layer: row.layer, source: row.source }} />
    </span>
  );
}

/** 被盖住或没用上的值：“MusicBrainz：Sony Music”，没用上的写原因。 */
function OverriddenCell({ row }: { row: FieldProvenanceDTO }) {
  if (row.overridden.length === 0) return <>{none}</>;
  return (
    <ul className={styles.plainList}>
      {row.overridden.map((other, index) => (
        <li key={index}>
          {layerText(other.layer, other.source)}：{fieldValueText(row.field, other.value)}
          {other.reason !== undefined ? <span className={styles.reason}>（{layerReasonLabel(other.reason)}）</span> : null}
        </li>
      ))}
    </ul>
  );
}

const provenanceColumns = (trackTitle: ((id: string) => string) | undefined): Column<FieldProvenanceDTO>[] => [
  ...(trackTitle === undefined
    ? []
    : [{ id: "track", header: "曲目", cell: (row: FieldProvenanceDTO) => (row.track_id === undefined ? none : trackTitle(row.track_id)) }]),
  { id: "field", header: "字段", rowHeader: true, cell: (row) => <FieldCell row={row} /> },
  { id: "value", header: "显示的值", cell: (row) => fieldValueText(row.field, row.value) },
  { id: "layer", header: "来自", cell: (row) => layerText(row.layer, row.source) },
  { id: "overridden", header: "其他层的值", cell: (row) => <OverriddenCell row={row} /> },
];

const rowKey = (row: { field: string; track_id?: string | undefined }) => `${row.track_id ?? ""}:${row.field}`;

/** 一行依据的明细：按层写出处。原文片段、文件路径与候选值只在管理员接口里有。 */
function EvidenceDetailCell({ row }: { row: ReleaseFieldEvidenceDTO }) {
  const evidence = row.evidence;
  const facts: [string, ReactNode][] = [];
  if (evidence.model !== undefined) facts.push(["模型", evidence.model]);
  if (evidence.sources !== undefined && evidence.sources.length > 0) {
    facts.push([
      "原文",
      <ul className={styles.plainList}>
        {evidence.sources.map((source, index) => (
          <li key={index}>
            {source.path ?? source.directory ?? source.cue ? <code className={styles.path}>{source.path ?? source.directory ?? source.cue}</code> : null}
            {source.tag === undefined ? null : <span className={styles.tag}>{source.tag}</span>}
            <q>{source.quote}</q>
          </li>
        ))}
      </ul>,
    ]);
  }
  if (evidence.source_kind !== undefined) facts.push(["来源", evidenceSourceLabel(evidence.source_kind)]);
  if (evidence.field_key !== undefined) facts.push(["标签键", <code>{evidence.field_key}</code>]);
  if (evidence.directory !== undefined) facts.push(["目录", <code className={styles.path}>{evidence.directory}</code>]);
  if (evidence.path !== undefined) facts.push(["文件", <code className={styles.path}>{evidence.path}</code>]);
  if (evidence.tags !== undefined && evidence.tags.length > 0) {
    facts.push([
      "标签",
      <ul className={styles.plainList}>
        {evidence.tags.map((tag, index) => (
          <li key={index}>
            <code className={styles.path}>{tag.path}</code> <span className={styles.tag}>{tag.tag}</span> <q>{tag.quote}</q>
          </li>
        ))}
      </ul>,
    ]);
  }
  if (evidence.candidates !== undefined && evidence.candidates.length > 0) {
    facts.push([
      "候选值",
      <ul className={styles.plainList}>
        {evidence.candidates.map((candidate, index) => (
          <li key={index}>{fieldValueText(row.field, candidate)}</li>
        ))}
      </ul>,
    ]);
  }
  if (evidence.observed_value !== undefined) facts.push(["扫描原值", fieldValueText(row.field, evidence.observed_value)]);
  if (evidence.rule_id !== undefined) facts.push(["规则", <code>{evidence.rule_id}</code>]);
  if (evidence.confidence !== undefined) facts.push(["可信度", confidenceLabel(evidence.confidence)]);
  if (evidence.inferred === true) facts.push(["推断", "是"]);
  if (evidence.reason !== undefined && evidence.reason !== "") facts.push(["原因", reasonCodeLabel(evidence.reason)]);
  if (evidence.external_id !== undefined) facts.push(["外部编号", <code>{evidence.external_id}</code>]);
  if (evidence.snapshot_id !== undefined) facts.push(["快照", <code>{evidence.snapshot_id}</code>]);
  if (evidence.fetched_at !== undefined) facts.push(["取回时间", new Date(evidence.fetched_at).toLocaleString("zh-CN")]);
  if (evidence.description !== undefined) facts.push(["规则说明", evidence.description]);
  if (evidence.inputs !== undefined && evidence.inputs.length > 0) {
    facts.push([
      "依据",
      <ul className={styles.plainList}>
        {evidence.inputs.map((input, index) => (
          <li key={index}>
            {evidenceFieldLabel(input.field)}（{fieldLayerName(input.layer)}）：{fieldValueText(input.field, input.value)}
          </li>
        ))}
      </ul>,
    ]);
  }
  if (evidence.operation_id !== undefined) facts.push(["操作", <code>{evidence.operation_id}</code>]);
  if (facts.length === 0) return <>{none}</>;
  return (
    <dl className={styles.facts}>
      {facts.map(([term, detail]) => (
        <div key={term} className={styles.fact}>
          <dt>{term}</dt>
          <dd>{detail}</dd>
        </div>
      ))}
    </dl>
  );
}

function stateText(row: ReleaseFieldEvidenceDTO): string {
  if (row.shown) return "显示中";
  if (!row.valid) return row.reason === undefined ? "未用上" : layerReasonLabel(row.reason);
  return row.reason === undefined ? "被盖住" : layerReasonLabel(row.reason);
}

const evidenceColumns = (trackTitle: (id: string) => string): Column<ReleaseFieldEvidenceDTO>[] => [
  { id: "field", header: "字段", rowHeader: true, cell: (row) => (row.track_id === undefined ? evidenceFieldLabel(row.field) : `${trackTitle(row.track_id)} · ${evidenceFieldLabel(row.field)}`) },
  { id: "layer", header: "层", cell: (row) => layerText(row.layer, row.source) },
  { id: "value", header: "取值", cell: (row) => fieldValueText(row.field, row.value) },
  { id: "state", header: "状态", cell: stateText },
  { id: "evidence", header: "依据", cell: (row) => <EvidenceDetailCell row={row} /> },
];

function GroupingEvidence({ grouping }: { grouping: ReleaseGroupingEvidenceDTO | null }) {
  if (grouping === null) return <p>没有归组依据。</p>;
  return (
    <dl className={styles.facts}>
      <div className={styles.fact}>
        <dt>归组方式</dt>
        <dd>{candidateKindLabel(grouping.candidate_kind)}</dd>
      </div>
      <div className={styles.fact}>
        <dt>规则</dt>
        <dd>
          <code>{grouping.rule_id}</code>
        </dd>
      </div>
      <div className={styles.fact}>
        <dt>原因</dt>
        <dd>
          {grouping.reason_codes.length === 0 ? (
            none
          ) : (
            <ul className={styles.plainList}>
              {grouping.reason_codes.map((code, index) => (
                <li key={index}>{reasonCodeLabel(code)}</li>
              ))}
            </ul>
          )}
        </dd>
      </div>
      <div className={styles.fact}>
        <dt>来源引用</dt>
        <dd>
          {grouping.source_refs.length === 0 ? (
            none
          ) : (
            <ul className={styles.plainList}>
              {grouping.source_refs.map((ref, index) => (
                <li key={index}>
                  <code className={styles.path}>{ref}</code>
                </li>
              ))}
            </ul>
          )}
        </dd>
      </div>
    </dl>
  );
}

function EvidenceDetail({ evidence, trackTitle }: { evidence: ReleaseEvidenceDTO; trackTitle: (id: string) => string }) {
  return (
    <div className={styles.detail}>
      {evidence.truncated ? <Notice tone="warning">依据太长，只显示了前面一部分。</Notice> : null}
      {evidence.fields.length === 0 ? (
        <p>没有字段依据。</p>
      ) : (
        <DataTable
          caption="逐层依据"
          columns={evidenceColumns(trackTitle)}
          rows={evidence.fields}
          rowKey={(row) => `${rowKey(row)}:${row.layer}:${row.source ?? ""}`}
        />
      )}
      <h4 className={styles.subheading}>归组依据</h4>
      <GroupingEvidence grouping={evidence.grouping} />
    </div>
  );
}

// 完整依据接口只有管理员能读：403 只会在角色刚被改动时出现，404 表示版本已经不可见。
const failureMessages = {
  forbidden: "你没有权限查看完整依据。",
  not_found: "这个版本已经找不到了，可能刚重新扫描过。",
} as const;

/**
 * 管理员的完整依据：每个字段每一层的取值与出处（模型引用的原文与位置、扫描的标签键与目录、候选值、外部编号与快照、程序规则）
 * 以及归组依据。点了按钮才请求，按钮留在原处：加载中忙碌、之后可重新加载，焦点不丢；失败就地提示，不影响页面其他部分。
 */
function FullEvidence({ releaseId, trackTitle }: { releaseId: string; trackTitle: (id: string) => string }) {
  const headingId = useId();
  const [requested, setRequested] = useState(false);
  const evidence = useReleaseEvidence(releaseId, requested);
  const loading = requested && evidence.isFetching;
  return (
    <section className={styles.full} aria-labelledby={headingId}>
      <h3 id={headingId} className={styles.subheading}>
        完整依据
      </h3>
      <div>
        <Button busy={loading} onClick={() => (requested ? void evidence.refetch() : setRequested(true))}>
          {loading ? "正在加载…" : requested ? "重新加载完整依据" : "查看完整依据"}
        </Button>
      </div>
      {!requested ? null : evidence.data !== undefined ? (
        <>
          {evidence.isError ? <FailureNotice error={evidence.error} messages={failureMessages} /> : null}
          <EvidenceDetail evidence={evidence.data} trackTitle={trackTitle} />
        </>
      ) : evidence.isError ? (
        <FailureNotice error={evidence.error} messages={failureMessages} />
      ) : (
        <Skeleton label="正在加载完整依据" lines={4} />
      )}
    </section>
  );
}

/** “取值来历”折叠区块的 id：页头“需要关注”旁的入口据此展开它。 */
export const EVIDENCE_SECTION_ID = "release-evidence";

/**
 * 详情底部折叠的“取值来历”：逐个字段写页面显示的值来自哪一层（人工修改、模型修正、扫描、外部资料、程序推断），
 * 以及被盖住或没用上的其他层的值。所有登录用户都能读；曲目只列不是扫描值、或有其他层值的字段。
 * 管理员展开后多一个“查看完整依据”，其余用户从不请求管理员接口。换版本时（key）回到折叠。
 */
export function EvidenceSection({ release, isAdmin }: { release: ReleaseDetailDTO; isAdmin: boolean }) {
  const titles = new Map(release.media.flatMap((medium) => medium.tracks.map((track) => [track.id, track.title.trim() === "" ? "（无标题）" : track.title] as const)));
  const trackTitle = (id: string) => titles.get(id) ?? none;
  const releaseRows = release.provenance.filter((row) => row.track_id === undefined);
  const trackRows = release.provenance.filter((row) => row.track_id !== undefined && (row.layer !== "scan" || row.overridden.length > 0));
  return (
    <Disclosure id={EVIDENCE_SECTION_ID} title="取值来历" detail={`（${formatCount(releaseRows.length + trackRows.length)} 项）`}>
      <p className={styles.note}>
        每个字段的值按人工修改、模型修正、扫描、外部资料、程序推断的顺序取第一个可用的；“其他层的值”列出被盖住或没用上的值。
      </p>
      {releaseRows.length === 0 ? (
        <p>这个版本没有记录取值。</p>
      ) : (
        <DataTable caption="版本字段" columns={provenanceColumns(undefined)} rows={releaseRows} rowKey={rowKey} />
      )}
      {trackRows.length === 0 ? null : (
        <DataTable caption="曲目字段" columns={provenanceColumns(trackTitle)} rows={trackRows} rowKey={rowKey} />
      )}
      {isAdmin ? <FullEvidence releaseId={release.id} trackTitle={trackTitle} /> : null}
    </Disclosure>
  );
}
