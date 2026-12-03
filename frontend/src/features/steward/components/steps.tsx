import { ChevronRight } from "lucide-react";
import { useEffect, useState } from "react";
import { formatElapsed, summarizeSteps, type StepItem } from "../run/reduce";
import { isMusicRead, toolArgumentOf, toolFailureOf, toolImageOf, toolLabelOf, toolResultOf, toolSourcesOf, toolWritesOf } from "../tool-labels";
import { SourceList } from "./sources";
import styles from "./thread.module.css";

/** 读过的图片的小图（缩略图接口，长边 256，显示 48px）；读取失败时不显示。 */
function StepThumbnail({ rootId, path, embedded }: { rootId: string; path: string; embedded: boolean }) {
  const [failed, setFailed] = useState(false);
  if (failed) return null;
  const name = path.slice(path.lastIndexOf("/") + 1);
  const src = `/api/v1/library-roots/${encodeURIComponent(rootId)}/image?path=${encodeURIComponent(path)}`;
  return <img className={styles.stepThumb} src={src} alt={embedded ? `${name} 的内嵌封面` : name} width={48} height={48} loading="lazy" decoding="async" onError={() => setFailed(true)} />;
}

/**
 * 一次工具调用：图标、中文名称、主要参数（灰字），右侧是结果（数量或改动的说明）、失败原因、“进行中”或“等你确认”。参数来自曲库，只按文字显示。
 * 联网搜索（工具与模型自带的，C8）在下面列出搜到的结果：标题与域名；读过图片的那一步在下面显示小图。
 */
function StepRow({ item }: { item: StepItem }) {
  const { label, icon: Icon } = toolLabelOf(item.name, item.label);
  const image = item.status === "succeeded" ? toolImageOf(item.name, item.output) : null;
  const argument = toolArgumentOf(item.name, item.input, item.output);
  const result =
    item.status === "running"
      ? "进行中"
      : item.status === "awaiting_confirmation"
        ? "等你确认"
        : item.status === "failed"
          ? toolFailureOf(item.errorCode, item.name)
          : toolResultOf(item.name, item.input, item.output);
  return (
    <li className={styles.step} data-status={item.status} data-music={isMusicRead(item.name) || undefined}>
      <Icon size={14} aria-hidden="true" />
      <span className={styles.stepName}>
        {label}
        {argument === null ? null : <span className={styles.stepArg}>{argument}</span>}
      </span>
      {result === null ? <span /> : <span className={styles.stepResult}>{result}</span>}
      {image === null ? null : <StepThumbnail key={`${image.rootId}:${image.path}`} {...image} />}
      {item.status === "succeeded" ? <SourceList sources={toolSourcesOf(item.name, item.output, item.input)} label={`${label}的结果`} className={styles.stepSources} /> : null}
    </li>
  );
}

/**
 * 过程：进行中逐条列出；结束后收成一行摘要，点开再看条目。只有只读工具时写“查了 N 处资料，用时 X”，
 * 执行过改动类工具（播放控制、收藏、歌单、历史的写入，曲库与艺人的治理）时写“做了 N 步，用时 X”；
 * 什么也没执行、只有等确认的修改时写“N 项修改等你确认”。没有工具调用时不显示。
 */
export function Steps({ items, live, elapsedMs = null }: { items: readonly StepItem[]; live: boolean; /** 这一回合的实际等待时间（收起后的“用时”）。 */ elapsedMs?: number | null }) {
  if (items.length === 0) return null;
  const list = (
    <ul className={styles.stepList}>
      {items.map((item, index) => (
        <StepRow key={`${index}:${item.callId}`} item={item} />
      ))}
    </ul>
  );
  if (live) return <div className={styles.steps}>{list}</div>;
  const { count } = summarizeSteps(items);
  const awaiting = items.filter((item) => item.status === "awaiting_confirmation").length;
  const done =
    count === 0 && awaiting > 0 ? `${awaiting} 项修改等你确认` : items.some((item) => item.executed && toolWritesOf(item.name)) ? `做了 ${count} 步` : `查了 ${count} 处资料`;
  return (
    <details className={styles.steps}>
      <summary className={styles.stepSummary}>
        <ChevronRight size={14} aria-hidden="true" className={styles.chevron} />
        {elapsedMs === null || count === 0 ? done : `${done}，用时 ${formatElapsed(elapsedMs)}`}
      </summary>
      {list}
    </details>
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
  const now = useNow(startedAt === null ? null : 1000);
  const label = `第 ${Math.max(step, 1)} 步`;
  return <p className={styles.progress}>{startedAt === null ? label : `${label} · 已用 ${formatClock(now - Date.parse(startedAt))}`}</p>;
}
