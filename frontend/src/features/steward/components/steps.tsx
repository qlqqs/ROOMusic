import { ChevronRight, LoaderCircle } from "lucide-react";
import { type ReactNode, useEffect, useState } from "react";
import { formatElapsed, NATIVE_SEARCH, type StepItem } from "../run/reduce";
import { isMusicRead, toolArgumentOf, toolFailureOf, toolImageOf, toolLabelOf, toolResultOf, toolSourcesOf, toolWritesOf } from "../tool-labels";
import { SourceList } from "./sources";
import styles from "./thread.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** 读过的图片的小图（缩略图接口，长边 256，显示 48px）；读取失败时不显示。 */
function StepThumbnail({ rootId, path, embedded }: { rootId: string; path: string; embedded: boolean }) {
  const m = useMessages(stewardMessages);
  const [failed, setFailed] = useState(false);
  if (failed) return null;
  const name = path.slice(path.lastIndexOf("/") + 1);
  const src = `/api/v1/library-roots/${encodeURIComponent(rootId)}/image?path=${encodeURIComponent(path)}`;
  return <img className={styles.stepThumb} src={src} alt={embedded ? m.embeddedCover(name) : name} width={48} height={48} loading="lazy" decoding="async" onError={() => setFailed(true)} />;
}

/**
 * 一次工具调用：图标、中文名称、主要参数（灰字），右侧是结果（数量或改动的说明）、失败原因、“进行中”或“等你确认”。参数来自曲库，只按文字显示。
 * 联网搜索（工具与模型自带的，C8）在下面列出搜到的结果：标题与域名；读过图片的那一步在下面显示小图。
 */
function StepRow({ item }: { item: StepItem }) {
  const m = useMessages(stewardMessages);
  const { label, icon: Icon } = toolLabelOf(item.name, item.label);
  const image = item.status === "succeeded" ? toolImageOf(item.name, item.output) : null;
  const argument = toolArgumentOf(item.name, item.input, item.output);
  const result =
    item.status === "running"
      ? m.inProgress
      : item.status === "awaiting_confirmation"
        ? m.awaitingYou
        : item.status === "failed"
          ? toolFailureOf(item.errorCode, item.name)
          : toolResultOf(item.name, item.input, item.output);
  return (
    <li className={styles.step} data-status={item.status} data-music={isMusicRead(item.name) || undefined}>
      {item.status === "running" ? <LoaderCircle className={styles.spin} size={14} aria-hidden="true" /> : <Icon size={14} aria-hidden="true" />}
      <span className={styles.stepName}>
        {label}
        {argument === null ? null : <span className={styles.stepArg}>{argument}</span>}
      </span>
      {result === null ? <span /> : <span className={styles.stepResult}>{result}</span>}
      {image === null ? null : <StepThumbnail key={`${image.rootId}:${image.path}`} {...image} />}
      {item.status === "succeeded" ? <SourceList sources={toolSourcesOf(item.name, item.output, item.input)} label={m.resultsOf(label)} className={styles.stepSources} /> : null}
    </li>
  );
}

/** 过程里的一段话（“我查一下”）：小圆点加次要色文字；Markdown 只取纯文本，按文本节点渲染。 */
function NarrationRow({ text }: { text: string }) {
  return <li className={styles.narration}>{plainTextOf(text)}</li>;
}

/** Markdown 的纯文本：去掉链接地址、强调与代码记号、标题与列表记号，连成一段。 */
export function plainTextOf(markdown: string): string {
  return markdown
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/^\s{0,3}(?:#{1,6}\s+|[-*+]\s+|\d+[.)]\s+|>\s?)/gm, "")
    .replace(/(\*\*|__|\*|`+|~~)/g, "")
    .replace(/\s+/g, " ")
    .trim();
}

/** 改动类调用（播放、收藏、歌单、治理等）：收起过程时仍各占一行露在外面。 */
function isWrite(item: StepItem): boolean {
  return toolWritesOf(item.name) || item.write === true;
}

export type Narration = { index: number; text: string };

/** 条目与过程里的话按时间排：第 i 段话排在“之前的文字段数”大于 i 的第一个条目之前。 */
function ledgerOf(items: readonly StepItem[], narration: readonly Narration[]): ReactNode[] {
  const rows: ReactNode[] = [];
  let next = 0;
  const flush = (upTo: number) => {
    while (next < narration.length && (narration[next]?.index ?? 0) < upTo) {
      const entry = narration[next];
      if (entry !== undefined) rows.push(<NarrationRow key={`t${entry.index}`} text={entry.text} />);
      next += 1;
    }
  };
  items.forEach((item, index) => {
    flush(item.name === NATIVE_SEARCH ? item.textsBefore - 1 : item.textsBefore);
    rows.push(<StepRow key={`${index}:${item.callId}`} item={item} />);
  });
  flush(Number.POSITIVE_INFINITY);
  return rows;
}

type StepsProps = {
  items: readonly StepItem[];
  /** 过程里的话（第几段与原文）。 */
  narration?: readonly Narration[];
  live: boolean;
  /** 这一回合的实际等待时间（收起后的“用时”）。 */
  elapsedMs?: number | null;
  /** 已经在方案卡片、审查结果里显示的调用：收起后不再单独露出。 */
  placed?: ReadonlySet<string>;
  /** 进行中的进度（第几步、开始时间）。 */
  progress?: { step: number; startedAt: string | null } | null;
  /** 进行中、在等模型的下一段输出：末尾一行“正在想…”。 */
  waiting?: boolean;
};

const noNarration: readonly Narration[] = [];
const noIds: ReadonlySet<string> = new Set();

/**
 * 过程：一本细线账簿。进行中时第一行是进度（转圈、第几步、已用多久），下面逐条列出条目与过程里的话，在等模型时末尾是“正在想…”。
 * 结束后收成一行摘要：“查了 N 处资料，用时 X”（只数执行过的只读调用；没有时只写用时）；什么也没执行、只有等确认的修改时写
 * “N 项修改等你确认”。收起时执行过的改动类调用各占一行露在摘要下面（已在方案卡片、审查结果里的除外）；点开后按时间列出全部。
 */
export function Steps({ items, narration = noNarration, live, elapsedMs = null, placed = noIds, progress = null, waiting = false }: StepsProps) {
  const m = useMessages(stewardMessages);
  const [open, setOpen] = useState(false);
  if (live) {
    if (items.length === 0 && narration.length === 0 && !waiting && progress === null) return null;
    return (
      <div className={styles.steps} data-live="">
        {progress === null ? null : <RunProgress step={progress.step} startedAt={progress.startedAt} />}
        <ul className={styles.stepList}>
          {ledgerOf(items, narration)}
          {waiting ? <li className={styles.thinking}>{m.thinking}</li> : null}
        </ul>
      </div>
    );
  }
  if (items.length === 0) return null;
  const executed = items.filter((item) => item.executed);
  const reads = executed.filter((item) => !isWrite(item)).length;
  const awaiting = items.filter((item) => item.status === "awaiting_confirmation").length;
  const elapsed = elapsedMs === null ? null : m.elapsed(formatElapsed(elapsedMs));
  const summary =
    executed.length === 0 && awaiting > 0
      ? m.awaitingChanges(awaiting)
      : reads > 0
        ? elapsed === null
          ? m.reads(reads)
          : m.readsElapsed(reads, elapsed)
        : (elapsed ?? m.stepsDone(executed.length));
  const exposed = executed.filter((item) => isWrite(item) && !placed.has(item.callId));
  return (
    <div className={styles.steps}>
      <details open={open} onToggle={(event) => setOpen(event.currentTarget.open)}>
        <summary className={styles.stepSummary}>
          <ChevronRight size={14} aria-hidden="true" className={styles.chevron} />
          {summary}
        </summary>
        <ul className={styles.stepList}>{ledgerOf(items, narration)}</ul>
      </details>
      {open || exposed.length === 0 ? null : (
        <ul className={styles.stepList}>
          {exposed.map((item, index) => (
            <StepRow key={`${index}:${item.callId}`} item={item} />
          ))}
        </ul>
      )}
    </div>
  );
}

/** 每 interval 毫秒换一次的当前时间；interval 为 null 时不走。 */
function useNow(interval: number | null): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (interval === null) return;
    const timer = window.setInterval(() => setNow(Date.now()), interval);
    return () => window.clearInterval(timer);
  }, [interval]);
  return now;
}

/** m:ss，超过一小时是 h:mm:ss。 */
export function formatClock(ms: number): string {
  const total = Math.floor(Math.max(0, ms) / 1000);
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = String(total % 60).padStart(2, "0");
  return hours > 0 ? `${hours}:${String(minutes).padStart(2, "0")}:${seconds}` : `${minutes}:${seconds}`;
}

/**
 * 进行中的进度：第几步、从服务端的运行开始时间算起已用多久，每秒刷新；刷新或接回后随回放的 run_started 接着算。
 * 还没收到开始时间（旧后端）时只写第几步。读屏不逐秒播报。
 */
export function RunProgress({ step, startedAt }: { step: number; startedAt: string | null }) {
  const m = useMessages(stewardMessages);
  const now = useNow(startedAt === null ? null : 1000);
  const label = m.stepN(Math.max(step, 1));
  return (
    <p className={styles.progress}>
      <LoaderCircle className={styles.spin} size={14} aria-hidden="true" />
      {startedAt === null ? label : m.stepElapsed(label, formatClock(now - Date.parse(startedAt)))}
    </p>
  );
}
