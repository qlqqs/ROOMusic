import { Link } from "@tanstack/react-router";
import { Hand, MoreHorizontal, Plus } from "lucide-react";
import { Button, LoadFailure, MenuButton, Skeleton, Spinner, VisuallyHidden } from "../../../shared/ui";
import type { ConversationListItemDTO } from "../api/decoders";
import { useConversations } from "../hooks/use-conversations";
import { useReviewSnapshot } from "../hooks/use-plans";
import { useRunningConversations } from "../hooks/use-run";
import type { ReviewEntry } from "../run/review-store";
import { titleOf, useConversationActions } from "./conversation-actions";
import styles from "./session-list.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";
import { PRIVATE_PROPS } from "../../../shared/diagnostics";

type Group = { label: string; items: ConversationListItemDTO[] };

/** 当天零点与本周一零点（浏览器所在时区）。 */
function boundaries(now: Date): { today: number; week: number } {
  const today = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const weekday = (today.getDay() + 6) % 7;
  return { today: today.getTime(), week: today.getTime() - weekday * 24 * 60 * 60 * 1000 };
}

/** 按最后活动时间分成今天、本周、更早；空的组不出现。列表本身已按时间倒序。 */
export function groupConversations(items: readonly ConversationListItemDTO[], now: Date = new Date()): Group[] {
  const m = messagesFor(stewardMessages);
  const { today, week } = boundaries(now);
  const groups: Group[] = [
    { label: m.today, items: [] },
    { label: m.thisWeek, items: [] },
    { label: m.earlier, items: [] },
  ];
  for (const item of items) {
    const time = Date.parse(item.updated_at);
    const group = time >= today ? groups[0] : time >= week ? groups[1] : groups[2];
    group?.items.push(item);
  }
  return groups.filter((group) => group.items.length > 0);
}

/** 有未处理方案的对话（等你确认）：会话列表与卡片下拉里单独成组放在最前。 */
export function isAwaitingItem(item: ConversationListItemDTO): boolean {
  return item.run_status === "awaiting_confirmation" || (item.pending_item_count ?? 0) > 0;
}

/** 会话列表的分组：有等你确认的对话时顶部单独一组“等你确认”，其余按今天、本周、更早。 */
export function groupSessions(items: readonly ConversationListItemDTO[], now: Date = new Date()): Group[] {
  const m = messagesFor(stewardMessages);
  const awaiting = items.filter(isAwaitingItem);
  const rest = groupConversations(items.filter((item) => !isAwaitingItem(item)), now);
  return awaiting.length === 0 ? rest : [{ label: m.awaitingYou, items: awaiting }, ...rest];
}

/**
 * 行尾的状态记号：回答中（转圈）、等你确认（手形加项数）、有新回答（圆点）；文字说明（sessionStateOf）给读屏。
 * 都没有时不渲染。
 */
export function SessionMark({ item, running, state }: { item: ConversationListItemDTO; running: boolean; state: string | null }) {
  const m = useMessages(stewardMessages);
  if (state === null) return null;
  const pending = item.pending_item_count ?? 0;
  return (
    <span className={styles.mark}>
      {running ? (
        <Spinner size={13} />
      ) : isAwaitingItem(item) ? (
        <span className={styles.awaiting} aria-hidden="true">
          <Hand size={12} />
          {pending > 0 ? pending : null}
        </span>
      ) : item.unread === true ? (
        <span className={styles.unreadDot} aria-hidden="true" />
      ) : null}
      <VisuallyHidden>{m.stateParen(state)}</VisuallyHidden>
    </span>
  );
}

type SessionListProps = {
  currentId: string | null;
  onNew: () => void;
  /** 删除的是当前会话时，调用方换到空白新对话。 */
  onDeleted: (id: string) => void;
  /** 点了某个会话（手机上据此切回对话屏）。 */
  onPicked?: () => void;
  /** 手机的列表屏标题栏里另有“新对话”，这里不再放。 */
  showNew?: boolean;
};

/** 会话是不是在运行：本页有这次运行，或服务端说它在运行。 */
export function isRunningItem(item: ConversationListItemDTO, local: boolean): boolean {
  return local || item.status === "running" || item.run_status === "running";
}

/**
 * 会话名下的状态（文字，不只靠颜色）：正在回答（本页正在审查时是“审查中”）、未处理方案里有几项等你确认（C7；
 * C10 的 run_status 是 awaiting_confirmation 而项数缺失时写“等你确认”）、运行结束后还没打开看过（“有新回答”，C10）。都没有时是 null。
 */
export function sessionStateOf(item: ConversationListItemDTO, running: boolean, reviews: ReadonlyMap<string, ReviewEntry>): string | null {
  const m = messagesFor(stewardMessages);
  const reviewing = [...reviews.values()].some((entry) => entry.conversationId === item.id && entry.live?.reviewing === true);
  const pending = item.pending_item_count ?? 0;
  const awaiting = pending > 0 ? m.pendingItems(pending) : item.run_status === "awaiting_confirmation" ? m.awaitingYou : null;
  const parts = [running ? (reviewing ? m.reviewing : m.answering) : null, awaiting, !running && item.unread === true ? m.newAnswer : null];
  const text = parts.filter((part) => part !== null).join(m.stateJoin);
  return text === "" ? null : text;
}

/**
 * 整页左侧的会话列表：标题行右侧是“新对话”；等你确认的对话单独一组在最前，其余按时间分组；每行是标题与行尾的状态记号
 * （正在回答、等你确认、有新回答），每项可以改名、删除。
 */
export function SessionList({ currentId, onNew, onDeleted, onPicked, showNew = true }: SessionListProps) {
  const m = useMessages(stewardMessages);
  const query = useConversations();
  const runs = useRunningConversations();
  const reviews = useReviewSnapshot();
  const { actionsFor, dialogs } = useConversationActions({ onDeleted });
  return (
    <nav className={styles.sessions} aria-label={m.conversations}>
      {showNew ? (
        <header className={styles.head}>
          <h2 className={styles.heading}>{m.conversations}</h2>
          <Button variant="icon" icon={<Plus size={16} />} label={m.newConversation} onClick={onNew} />
        </header>
      ) : null}
      {query.isPending ? <Skeleton label={m.loadingConversation} lines={4} /> : null}
      {query.isError && query.data === undefined ? <LoadFailure error={query.error} onRetry={query.refetch} title={m.loadConversationsFailed} /> : null}
      {query.data !== undefined && query.data.items.length === 0 ? <p className={styles.none}>{m.noConversations}</p> : null}
      {query.data === undefined
        ? null
        : groupSessions(query.data.items).map((group) => (
            <section key={group.label} className={styles.group} aria-label={group.label}>
              <h3 className={styles.groupLabel}>{group.label}</h3>
              <ul className={styles.list}>
                {group.items.map((item) => {
                  const running = isRunningItem(item, runs.has(item.id));
                  const state = sessionStateOf(item, running, reviews);
                  return (
                    <li key={item.id} className={styles.row}>
                      <Link
                        to="/steward/$conversationId"
                        params={{ conversationId: item.id }}
                        className={styles.item}
                        aria-current={item.id === currentId ? "page" : undefined}
                        onClick={onPicked}
                      >
                        <span className={styles.title} {...PRIVATE_PROPS}>{titleOf(item)}</span>
                        <SessionMark item={item} running={running} state={state} />
                      </Link>
                      <span className={styles.more}>
                        <MenuButton label={m.conversationActions(titleOf(item))} icon={<MoreHorizontal size={16} />} iconOnly actions={actionsFor(item, running)} />
                      </span>
                    </li>
                  );
                })}
              </ul>
            </section>
          ))}
      {dialogs}
    </nav>
  );
}
