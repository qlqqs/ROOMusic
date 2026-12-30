import { AudioWaveform, Bookmark, Clock3, Disc3, Eye, FileAudio, HardDriveDownload, Hash, type LucideIcon, Music, Tag, Type, UserRound } from "lucide-react";
import { type ReactNode, useCallback, useLayoutEffect, useRef } from "react";
import { StatusTag, useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { ArtworkDTO } from "../api/decoders";
import type { AudioEntry, CellValue, ComparisonCell, ComparisonColumn, ComparisonModel, ComparisonRow, FactKey, SharedFact } from "../comparison";
import { Cover } from "./cover";
import { DefaultVersionTag } from "./default-version-tag";
import styles from "./release-comparison.module.css";
import { formatCount } from "../../../shared/lib/number";
import { messagesFor, punct, useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

/** 每一项的图标：图标栏、“相同”一行与窄屏共用；文字（行名）在悬停提示与读屏里。 */
const FACT_ICONS: Readonly<Record<FactKey, LucideIcon>> = {
  title: Type,
  album_artist: UserRound,
  media: Disc3,
  source_type: HardDriveDownload,
  media_type: Disc3,
  formats: AudioWaveform,
  codec: FileAudio,
  content: Clock3,
  label: Tag,
  genre: Music,
  ids: Hash,
};

export type ComparisonViewProps = {
  model: ComparisonModel;
  /** 生效中的默认发行；自动选择时为 null，没有任何列带标签。 */
  defaultReleaseId: string | null;
  /** 各发行的封面（来自组详情的成员摘要）；没有的写唱片图标。 */
  artworks: ReadonlyMap<string, ArtworkDTO | null>;
  /** “查看此发行”的链接，由调用方生成（路由 Link，组件不依赖路由）。short 是窄屏的短写法。 */
  renderViewLink: (column: ComparisonColumn, short: boolean) => ReactNode;
};

/** 与基准不同的格的读屏说明：基准是正在查看的发行时说“正在查看的发行”，否则说第一列的名字。 */
function useDiffersText(model: ComparisonModel): string {
  const m = useMessages(catalogMessages);
  return model.current === null ? m.differsFrom(model.columns[model.baseline]?.label.name ?? "") : m.differsFromViewing;
}

/** 顶部“相同”一行：所有发行都有且都相同的项，图标加值；项名在悬停提示与读屏里。没有这样的项时不渲染。 */
export function SharedFacts({ facts }: { facts: readonly SharedFact[] }) {
  const m = useMessages(catalogMessages);
  if (facts.length === 0) return null;
  return (
    <div className={styles.shared}>
      <span className={styles.sharedLead} aria-hidden="true">
        {m.sameLead}
      </span>
      <ul className={styles.sharedList} aria-label={m.sameForAll}>
        {facts.map((fact) => (
          <SharedItem key={fact.key} fact={fact} />
        ))}
      </ul>
    </div>
  );
}

function SharedItem({ fact }: { fact: SharedFact }) {
  const tip = useTooltip(fact.label);
  const Icon = FACT_ICONS[fact.key];
  return (
    <li className={styles.sharedItem} {...tip.triggerProps}>
      <Icon size={14} aria-hidden="true" />
      <VisuallyHidden>
        {fact.label}
        {punct().colon}
      </VisuallyHidden>
      {fact.text}
      {tip.tooltip}
    </li>
  );
}

/** 列头的名字：年份是大字，区分项在下面；年份未知时区分项当大字（data-fallback：它可能很长，最多两行、窄屏可以收缩）。 */
function ColumnName({ column }: { column: ComparisonColumn }) {
  const { year, detail } = column.label;
  if (year === null) {
    return (
      <span className={styles.year} data-fallback="">
        {detail}
      </span>
    );
  }
  return (
    <>
      <span className={styles.year}>{year}</span>
      {detail === null ? null : (
        <>
          {" "}
          <span className={styles.detail}>{detail}</span>
        </>
      )}
    </>
  );
}

/** 窄屏的默认发行：只放书签图标（与发行标签一致），文字给读屏与悬停提示，不和“正在查看”挤占名字的位置。 */
function DefaultMark() {
  const m = useMessages(catalogMessages);
  const tip = useTooltip(m.defaultRelease);
  return (
    <span className={styles.defaultMark} {...tip.triggerProps}>
      <Bookmark size={14} aria-hidden="true" />
      <VisuallyHidden>{m.defaultRelease}</VisuallyHidden>
      {tip.tooltip}
    </span>
  );
}

/** 正在查看的列写“正在查看”，其余是“查看此发行”（short：窄屏的“查看”）；默认发行另带“默认发行”标签，窄屏只带书签图标。 */
function ColumnActions({ index, column, model, defaultReleaseId, renderViewLink, short }: Pick<ComparisonViewProps, "model" | "defaultReleaseId" | "renderViewLink"> & { index: number; column: ComparisonColumn; short: boolean }) {
  const m = useMessages(catalogMessages);
  return (
    <>
      {index === model.current ? (
        <StatusTag tone="outline" icon={<Eye size={12} />}>
          {m.viewing}
        </StatusTag>
      ) : (
        renderViewLink(column, short)
      )}
      {column.id !== defaultReleaseId ? null : short ? <DefaultMark /> : <DefaultVersionTag />}
    </>
  );
}

/** 格的状态：基准列、与基准相同、与基准不同；编号行不比较。 */
function cellState(row: ComparisonRow, cell: ComparisonCell, index: number, baseline: number): "base" | "same" | "differs" | "plain" {
  if (row.key === "ids") return "plain";
  if (index === baseline) return "base";
  return cell.differs ? "differs" : "same";
}

/** 一种音频格式：大号数字，下面是编码与曲目数（有才写）；完整写法在悬停提示与读屏里。 */
function AudioLine({ entry }: { entry: AudioEntry }) {
  const m = useMessages(catalogMessages);
  const tip = useTooltip(entry.text);
  const sub = [entry.codec, entry.tracks === null ? null : m.tracks(entry.tracks)].filter((part) => part !== null).join(m.metaJoin);
  return (
    <li className={styles.audio} {...tip.triggerProps}>
      <span aria-hidden="true">
        <span className={styles.spec}>{entry.spec}</span>
        {sub === "" ? null : <span className={styles.sub}>{sub}</span>}
      </span>
      <VisuallyHidden>{entry.text}</VisuallyHidden>
      {tip.tooltip}
    </li>
  );
}

/** 曲目数差：“+1”“−2”（用减号，不用连字符）。 */
const deltaText = (delta: number): string => `${delta > 0 ? "+" : "−"}${formatCount(Math.abs(delta))}`;

function CellContent({ value }: { value: CellValue | null }) {
  const m = useMessages(catalogMessages);
  if (value === null) {
    return (
      <>
        <span aria-hidden="true">—</span>
        <VisuallyHidden>{m.noRecord}</VisuallyHidden>
      </>
    );
  }
  switch (value.kind) {
    case "text":
      return <span className={styles.text}>{value.text}</span>;
    case "audio":
      return (
        <ul className={styles.audioList} role="list">
          {value.entries.map((entry) => (
            <AudioLine key={entry.text} entry={entry} />
          ))}
        </ul>
      );
    case "content": {
      const { content } = value;
      return (
        <>
          <span className={styles.content} aria-hidden="true">
            <span className={styles.bar}>{content.share === null ? null : <span className={styles.fill} style={{ inlineSize: `${(content.share * 100).toFixed(1)}%` }} />}</span>
            <span className={styles.duration}>{content.duration ?? "—"}</span>
            <span className={styles.counts}>
              {content.counts}
              {content.delta === null ? null : <span className={styles.delta}>{deltaText(content.delta)}</span>}
            </span>
          </span>
          <VisuallyHidden>{content.text}</VisuallyHidden>
        </>
      );
    }
    case "ids":
      return (
        <span className={styles.ids}>
          {value.catalogNumber === null ? null : (
            <span>
              <VisuallyHidden>
                {m.catalogNumber}
                {punct().colon}
              </VisuallyHidden>
              {value.catalogNumber}
            </span>
          )}
          {value.barcode === null ? null : (
            <span>
              <VisuallyHidden>
                {m.barcode}
                {punct().colon}
              </VisuallyHidden>
              {value.barcode}
            </span>
          )}
        </span>
      );
  }
}

/** 行标题：图标加只给读屏的行名，鼠标悬停弹出同样的行名。 */
function RailHeader({ row }: { row: ComparisonRow }) {
  const tip = useTooltip(row.label);
  const Icon = FACT_ICONS[row.key];
  return (
    <th scope="row" role="rowheader" className={styles.rail} {...tip.triggerProps}>
      <Icon size={16} aria-hidden="true" />
      <VisuallyHidden>{row.label}</VisuallyHidden>
      {tip.tooltip}
    </th>
  );
}

/**
 * 宽屏：每个发行一列，最左一条图标栏标出每一行。第一行列头是封面、年份与区分项（列头的读屏名只有发行名），第二行是“正在查看”或“查看此发行”。
 * 正在查看的列浅金底、上沿一道金线；与基准不同的格左侧一道金色竖线、正文主色，相同的格用次要色，读屏另有说明（不只靠颜色）。
 * 列宽固定，放不下时在 scrollerRef 指向的区域里横向滚动，图标栏固定在左边；打开时正在查看的列不在可见区里，就横向滚到它（不动焦点）。
 * 显式写出 ARIA 角色，与 DataTable 相同。
 */
export function ComparisonGrid({ model, defaultReleaseId, artworks, renderViewLink, scrollerRef }: ComparisonViewProps & { scrollerRef: (element: HTMLElement | null) => void }) {
  const m = useMessages(catalogMessages);
  const differsText = useDiffersText(model);
  const viewing = model.current;
  const current = (index: number) => (index === viewing ? "" : undefined);
  const scroller = useRef<HTMLDivElement | null>(null);
  const attach = useCallback(
    (element: HTMLDivElement | null) => {
      scroller.current = element;
      scrollerRef(element);
    },
    [scrollerRef],
  );
  useLayoutEffect(() => {
    const element = scroller.current;
    if (viewing === null || element === null) return;
    const head = element.querySelector<HTMLElement>("th[data-current]");
    if (head === null) return;
    const rail = element.querySelector("th")?.getBoundingClientRect().width ?? 0;
    const left = head.getBoundingClientRect().left - element.getBoundingClientRect().left;
    if (left >= rail && left + head.offsetWidth <= element.clientWidth) return;
    element.scrollLeft += left - rail;
  }, [viewing]);
  return (
    <div ref={attach} className={styles.scroller}>
      <table className={styles.grid} role="table">
        <caption className={styles.caption}>{m.releaseComparison}</caption>
        <colgroup>
          <col className={styles.railColumn} />
          {model.columns.map((column) => (
            <col key={column.id} className={styles.releaseColumn} />
          ))}
        </colgroup>
        <thead role="rowgroup">
          <tr role="row">
            <th scope="col" role="columnheader" className={styles.rail}>
              <VisuallyHidden>{m.item}</VisuallyHidden>
            </th>
            {model.columns.map((column, index) => (
              <th key={column.id} scope="col" role="columnheader" className={styles.head} data-current={current(index)}>
                <span className={styles.cover}>
                  <Cover artwork={artworks.get(column.id) ?? null} title={column.label.name} variant="thumb" size={96} />
                </span>
                <ColumnName column={column} />
              </th>
            ))}
          </tr>
          <tr role="row">
            <td role="cell" className={styles.rail} />
            {model.columns.map((column, index) => (
              <td key={column.id} role="cell" className={styles.actions} data-current={current(index)}>
                <span className={styles.actionsRow}>
                  <ColumnActions index={index} column={column} model={model} defaultReleaseId={defaultReleaseId} renderViewLink={renderViewLink} short={false} />
                </span>
              </td>
            ))}
          </tr>
        </thead>
        <tbody role="rowgroup">
          {model.rows.map((row) => (
            <tr key={row.key} role="row" data-row={row.key}>
              <RailHeader row={row} />
              {row.cells.map((cell, index) => {
                const state = cellState(row, cell, index, model.baseline);
                return (
                  <td key={model.columns[index]?.id ?? index} role="cell" className={styles.cell} data-state={state} data-current={current(index)}>
                    <CellContent value={cell.value} />
                    {state === "differs" ? <VisuallyHidden>{differsText}</VisuallyHidden> : null}
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** 一种音频格式的短写法：参数，编码不全相同时加编码，一个发行有多种格式时加曲目数（“16/44.1 ALAC”“24/96（10 首）”）。 */
function audioToken(entry: AudioEntry): string {
  const m = messagesFor(catalogMessages);
  const head = entry.codec === null ? entry.spec : `${entry.spec} ${entry.codec}`;
  return entry.tracks === null ? head : `${head}${punct().paren(m.tracks(entry.tracks))}`;
}

/** 窄屏一行里的一项的短写法；时长未知写“—”，非基准发行的曲目数差沿用宽屏的正负号。 */
function tokenText(value: CellValue): string {
  const m = messagesFor(catalogMessages);
  switch (value.kind) {
    case "text":
      return value.text;
    case "audio":
      return value.entries.map(audioToken).join(punct().item);
    case "content": {
      const { duration, counts, delta } = value.content;
      return [duration ?? "—", counts].join(m.metaJoin) + (delta === null ? "" : ` ${deltaText(delta)}`);
    }
    case "ids":
      return [value.catalogNumber, value.barcode].filter((part) => part !== null).join(m.metaJoin);
  }
}

/** 读屏的写法：音频与时长用完整写法，其余同看得见的文字。 */
function tokenSpoken(value: CellValue): string | null {
  if (value.kind === "audio") return value.entries.map((entry) => entry.text).join(punct().item);
  if (value.kind === "content") return value.content.text;
  return null;
}

/** 窄屏把行分成三行：标题与专辑艺人（有差别时）、介质 / 音频 / 时长与曲目、厂牌 / 流派 / 编号与条码。 */
const STACK_LINES: readonly (readonly FactKey[])[] = [
  ["title", "album_artist"],
  ["media", "source_type", "media_type", "formats", "content"],
  ["label", "genre", "ids"],
];

/** 窄屏的一项：读屏先说项名；没有值（只有与基准不同时才出现）写“—”、读“没有记录”。 */
function StackToken({ row, cell, differsText, state }: { row: ComparisonRow; cell: ComparisonCell; differsText: string; state: ReturnType<typeof cellState> }) {
  const m = useMessages(catalogMessages);
  const shown = cell.value === null ? "—" : tokenText(cell.value);
  const spoken = cell.value === null ? m.noRecord : tokenSpoken(cell.value);
  return (
    <span className={styles.token} data-state={state} data-row={row.key}>
      <VisuallyHidden>
        {row.label}
        {punct().colon}
      </VisuallyHidden>
      {spoken === null ? shown : (
        <>
          <span aria-hidden="true">{shown}</span>
          <VisuallyHidden>{spoken}</VisuallyHidden>
        </>
      )}
      {state === "differs" ? <VisuallyHidden>{differsText}</VisuallyHidden> : null}
    </span>
  );
}

/**
 * 窄屏：逐个发行堆叠。每项是小封面、年份与区分项、“查看”或“正在查看”（默认发行另有书签图标），下面按行写出各项的值；
 * 与基准不同的值加粗、前面一个金色圆点，读屏另有说明；没有值的项不写，与基准不同时写“—”。正在查看的那一项浅金底、左侧一道金线。
 */
export function ComparisonStack({ model, defaultReleaseId, artworks, renderViewLink }: ComparisonViewProps) {
  const m = useMessages(catalogMessages);
  const differsText = useDiffersText(model);
  return (
    <ol className={styles.stack} aria-label={m.releaseComparison}>
      {model.columns.map((column, index) => (
        <li key={column.id} className={styles.stackItem} data-current={index === model.current ? "" : undefined}>
          <span className={styles.stackCover}>
            <Cover artwork={artworks.get(column.id) ?? null} title={column.label.name} variant="thumb" size={48} />
          </span>
          <p className={styles.stackName}>
            <ColumnName column={column} />
          </p>
          <span className={styles.stackActions}>
            <ColumnActions index={index} column={column} model={model} defaultReleaseId={defaultReleaseId} renderViewLink={renderViewLink} short />
          </span>
          {STACK_LINES.map((keys) => {
            const rows = model.rows.filter((row) => keys.includes(row.key));
            // 没有值的项不写，除非它与基准不同（基准有、这里没有）。
            const tokens = rows.flatMap((row) => {
              const cell = row.cells[index];
              return cell === undefined || (cell.value === null && !cell.differs) ? [] : [{ row, cell }];
            });
            if (tokens.length === 0) return null;
            return (
              <p key={keys.join()} className={styles.stackLine} data-line={keys[0]}>
                {tokens.map(({ row, cell }) => (
                  <StackToken key={row.key} row={row} cell={cell} differsText={differsText} state={cellState(row, cell, index, model.baseline)} />
                ))}
              </p>
            );
          })}
        </li>
      ))}
    </ol>
  );
}
