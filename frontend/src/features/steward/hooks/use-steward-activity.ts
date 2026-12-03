import { useSyncExternalStore } from "react";
import { getRunSnapshot, subscribeRuns } from "../run/run-store";
import { useConversations } from "./use-conversations";
import { useStewardEntry } from "./use-steward-settings";

export type StewardActivity = {
  /** 有对话在回答：本页有运行，或会话列表里有正在运行的。 */
  running: boolean;
  /** 等你确认的修改项数：会话列表里未处理方案的项数之和（只知道在等确认、不知道项数的算 1）。 */
  awaiting: number;
  /** 运行结束后还没打开看过的会话数（设置里的未读数）。 */
  unread: number;
};

/**
 * 顶栏与标签栏的管家入口要显示的状态。会话列表只在管家可用且接上模型时读，沿用列表现有的刷新时机
 * （运行结束、标记已读、窗口重新聚焦），不另加轮询。
 */
export function useStewardActivity(): StewardActivity {
  const { available, configured, unread } = useStewardEntry();
  const list = useConversations({ enabled: available && configured });
  const local = useSyncExternalStore(subscribeRuns, () => getRunSnapshot().runs.size > 0);
  const items = list.data?.items ?? [];
  const running = local || items.some((item) => item.status === "running" || item.run_status === "running");
  const awaiting = items.reduce((sum, item) => sum + ((item.pending_item_count ?? 0) > 0 ? (item.pending_item_count ?? 0) : item.run_status === "awaiting_confirmation" ? 1 : 0), 0);
  return { running, awaiting, unread };
}
