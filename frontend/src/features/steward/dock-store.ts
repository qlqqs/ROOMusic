import { useSyncExternalStore } from "react";
import type { StewardMode } from "./api/decoders";
import { noDismissed, type DismissedContext } from "./context/context";

// 面板的状态（应用级）：开没开、多宽、显示哪个会话、空白新对话预先选的模型。开关与宽度记在这个浏览器里；
// 会话 ID、草稿、草稿里点掉的上下文标签与对话区的提示只在内存里，登出或换用户时由应用调用 resetDock 清掉。

/** 空白新对话的用途：从“用 AI 生成歌单”进来时是 playlist，建议换成生成歌单的例子（面板与整页都是）。 */
export type NewConversationTopic = "playlist";

export type DockState = {
  open: boolean;
  /** 面板与整页当前的会话；null 是空白的新对话（发第一条消息时才创建）。只记读取成功过的会话。 */
  conversationId: string | null;
  /** 空白新对话在模型菜单里选的模型；创建会话后写进会话。null 表示用设置里的模型。 */
  newModel: string | null;
  /** 空白新对话在模式菜单里选的模式（C6）；创建会话时带上。null 是默认的 assistant。 */
  newMode: StewardMode | null;
  /**
   * 用户在应用里要的是空白新对话（“新对话”、标签栏、展开空白面板、记着的会话已不存在）：/steward 不再转到列表里最近的会话。
   * 打开某个会话后清掉；只在内存里，刷新页面后进 /steward 会转到最近的会话。
   */
  blankIntent: boolean;
  /** 空白新对话的用途；打开某个会话或另开新对话时清掉。 */
  newTopic: NewConversationTopic | null;
  /** 由用户打开面板：面板内容就绪后把焦点移进去（页面载入时按记住的开关打开的不移）。 */
  focusPending: boolean;
  /** 卡片宽度（px），左边缘拖动或用方向键改；null 是默认宽度（--layout-steward-width）。 */
  width: number | null;
};

const OPEN_KEY = "roomusic.steward.dock-open";
const WIDTH_KEY = "roomusic.steward.dock-width";

/** 卡片拖宽的范围（与 tokens.css 的 --layout-steward-width-min/-max 一致）与默认宽度。 */
export const DOCK_WIDTH_MIN = 360;
export const DOCK_WIDTH_MAX = 560;
export const DOCK_WIDTH_DEFAULT = 390;

function storedWidth(): number | null {
  const value = Number(window.localStorage.getItem(WIDTH_KEY) ?? "");
  return Number.isFinite(value) && value >= DOCK_WIDTH_MIN && value <= DOCK_WIDTH_MAX ? value : null;
}

let state: DockState = { open: window.localStorage.getItem(OPEN_KEY) === "1", conversationId: null, newModel: null, newMode: null, blankIntent: false, newTopic: null, focusPending: false, width: storedWidth() };
const listeners = new Set<() => void>();

function update(next: Partial<DockState>) {
  state = { ...state, ...next };
  for (const listener of listeners) listener();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function getDockState(): DockState {
  return state;
}

export function useDockState(): DockState {
  return useSyncExternalStore(subscribe, () => state);
}

/** focus：由用户的操作打开，面板就绪后把焦点移进去。 */
export function setDockOpen(open: boolean, { focus = false }: { focus?: boolean } = {}): void {
  window.localStorage.setItem(OPEN_KEY, open ? "1" : "0");
  update({ open, focusPending: open && focus });
}

/** 侧栏入口：用户点击开合。 */
export function toggleDock(): void {
  setDockOpen(!state.open, { focus: true });
}

/** 卡片换了会话（标题下拉）：新会话的对话区就绪后把焦点移进输入框。 */
export function requestDockFocus(): void {
  if (!state.focusPending) update({ focusPending: true });
}

/** 卡片宽度：夹在 360–560px 之间，记在这个浏览器里。 */
export function setDockWidth(width: number): void {
  const clamped = Math.round(Math.min(DOCK_WIDTH_MAX, Math.max(DOCK_WIDTH_MIN, width)));
  if (clamped === state.width) return;
  window.localStorage.setItem(WIDTH_KEY, String(clamped));
  update({ width: clamped });
}

/** 面板已经把焦点移进去了。 */
export function clearDockFocus(): void {
  if (state.focusPending) update({ focusPending: false });
}

export function setDockConversation(conversationId: string | null): void {
  if (conversationId === state.conversationId && (conversationId === null || !state.blankIntent)) return;
  update({
    conversationId,
    newModel: conversationId === null ? state.newModel : null,
    newMode: conversationId === null ? state.newMode : null,
    blankIntent: conversationId === null ? state.blankIntent : false,
    newTopic: conversationId === null ? state.newTopic : null,
  });
}

/** 要空白新对话：清掉当前会话，/steward 不转到最近的会话。topic 是这次新对话的用途。 */
export function startBlankConversation(topic: NewConversationTopic | null = null): void {
  update({ conversationId: null, blankIntent: true, newTopic: topic });
}

/** 标签栏进入：面板没有记着会话时给空白新对话，不转到列表里最近的会话。 */
export function preferBlankConversation(): void {
  if (!state.blankIntent) update({ blankIntent: true });
}

export function setNewConversationModel(model: string | null): void {
  update({ newModel: model });
}

export function setNewConversationMode(mode: StewardMode | null): void {
  update({ newMode: mode });
}

// ---- 草稿与对话区的提示：按会话 ID 存（空白新对话用 "new"），面板与整页共用；可订阅，
// 新对话创建后对话区按新会话重新挂载，之前的请求失败时写回的文字与提示也能显示出来。----

/** 对话区里就近显示的失败：新建会话失败；切换模型或模式失败；新对话建好了但预选的模型没有写进去（消息还没发）。 */
export type ViewNotice = { action: "create" | "model" | "mode" | "new_model" | "queue" | "withdraw"; error: unknown };

const drafts = new Map<string, string>();
const notices = new Map<string, ViewNotice>();
const dismissals = new Map<string, DismissedContext>();
const entryListeners = new Set<() => void>();

function notifyEntries() {
  for (const listener of entryListeners) listener();
}

function subscribeEntries(listener: () => void): () => void {
  entryListeners.add(listener);
  return () => entryListeners.delete(listener);
}

export function draftOf(key: string): string {
  return drafts.get(key) ?? "";
}

export function saveDraft(key: string, text: string): void {
  if (text === draftOf(key)) return;
  if (text === "") drafts.delete(key);
  else drafts.set(key, text);
  notifyEntries();
}

/** 把文字按顺序接到草稿现有内容之后，换行分隔（撤回或没有送达的插话放回输入框）。 */
export function appendDraft(key: string, texts: readonly string[]): void {
  const parts = [draftOf(key), ...texts].filter((text) => text.trim() !== "");
  if (parts.length > 0) saveDraft(key, parts.join("\n"));
}

export function useDraft(key: string): string {
  return useSyncExternalStore(subscribeEntries, () => draftOf(key));
}

export function setViewNotice(key: string, notice: ViewNotice | null): void {
  if (notice === null && !notices.has(key)) return;
  if (notice === null) notices.delete(key);
  else notices.set(key, notice);
  notifyEntries();
}

export function useViewNotice(key: string): ViewNotice | null {
  return useSyncExternalStore(subscribeEntries, () => notices.get(key) ?? null);
}

/** 这份草稿里点掉的上下文标签（面板与整页共用）；发出后清掉，开流前失败、文字放回输入框时一起放回。 */
export function dismissedContextOf(key: string): DismissedContext {
  return dismissals.get(key) ?? noDismissed;
}

export function setDismissedContext(key: string, dismissed: DismissedContext): void {
  if (dismissed === dismissedContextOf(key)) return;
  if (dismissed.page === null && dismissed.playback === null) dismissals.delete(key);
  else dismissals.set(key, dismissed);
  notifyEntries();
}

export function useDismissedContext(key: string): DismissedContext {
  return useSyncExternalStore(subscribeEntries, () => dismissedContextOf(key));
}

/**
 * resetDock 之后递增。异步操作（发送、建会话）开始时记下，返回后不一致就不再写草稿与提示：
 * 请求得到 401 时会话边界先清空这里，之后才轮到请求的失败处理，旧用户的文字不能留给下一个登录的人。
 */
let epoch = 0;

export function dockEpoch(): number {
  return epoch;
}

/** 登出或换用户：会话、草稿、提示与预选的模型属于上一个人。面板开关是这个浏览器的偏好，保留。 */
export function resetDock(): void {
  epoch += 1;
  drafts.clear();
  notices.clear();
  dismissals.clear();
  notifyEntries();
  update({ conversationId: null, newModel: null, newMode: null, blankIntent: false, newTopic: null, focusPending: false });
}
