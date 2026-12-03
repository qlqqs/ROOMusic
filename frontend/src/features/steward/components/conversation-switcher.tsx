import { Check, ChevronDown, History } from "lucide-react";
import { useMenu, type MenuAction } from "../../../shared/ui";
import { requestDockFocus, setDockConversation } from "../dock-store";
import { useConversations } from "../hooks/use-conversations";
import { useReviewSnapshot } from "../hooks/use-plans";
import { useRuns } from "../hooks/use-run";
import { titleOf } from "./conversation-actions";
import styles from "./panel.module.css";
import { groupSessions, isRunningItem, sessionStateOf } from "./session-list";

/** 下拉里最多列出的对话数。 */
const SWITCHER_LIMIT = 8;

/**
 * 管家卡片的标题（名字与当前对话的标题）做成下拉：列出最近的对话（分组同会话列表，等你确认的在最前），状态写在项右侧，当前的打勾；
 * 最后一项“全部对话”进整页（与“展开到整页”同一逻辑）。点一项就在卡片里换到这个对话，焦点回到输入框。
 */
export function ConversationSwitcher({ name, title, currentId, onAll }: { name: string; title: string; currentId: string | null; onAll: () => void }) {
  const query = useConversations();
  const runs = useRuns();
  const reviews = useReviewSnapshot();
  const groups = groupSessions(query.data?.items ?? []);
  let left = SWITCHER_LIMIT;
  const actions: MenuAction[] = [];
  for (const group of groups) {
    for (const item of group.items) {
      if (left === 0) break;
      left -= 1;
      const state = sessionStateOf(item, isRunningItem(item, runs.has(item.id)), reviews);
      actions.push({
        id: `conversation:${item.id}`,
        label: titleOf(item),
        icon: item.id === currentId ? <Check size={14} /> : <span />,
        ...(state === null ? {} : { hint: state }),
        group: group.label,
        onSelect: () => {
          if (item.id === currentId) return;
          setDockConversation(item.id);
          requestDockFocus();
        },
      });
    }
  }
  actions.push({ id: "all", label: "全部对话", icon: <History size={14} />, group: "all", untitledGroup: true, onSelect: onAll });
  const menu = useMenu({ label: "切换对话", actions, matchTriggerWidth: true });
  return (
    <>
      <h2 className={styles.heading}>
        <button type="button" className={styles.switcher} {...menu.triggerProps} aria-label={`${name}：${title === "" ? "新对话" : title}，切换对话`}>
          <span className={styles.name}>{name}</span>
          <span className={styles.session}>{title === "" ? "新对话" : title}</span>
          <ChevronDown className={styles.switcherChevron} size={14} aria-hidden="true" />
        </button>
      </h2>
      {menu.menu}
    </>
  );
}
