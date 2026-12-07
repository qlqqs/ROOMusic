import { viewerQueryKey } from "../auth";

export const stewardKeys = {
  tokens: (generation: number) => viewerQueryKey(generation, "steward", "tokens"),
  settings: (generation: number) => viewerQueryKey(generation, "steward", "settings"),
  conversations: (generation: number) => viewerQueryKey(generation, "steward", "conversations"),
  conversation: (generation: number, id: string) => viewerQueryKey(generation, "steward", "conversation", id),
  instance: (generation: number) => viewerQueryKey(generation, "steward", "instance"),
  allowlist: (generation: number) => viewerQueryKey(generation, "steward", "allowlist"),
  memories: (generation: number) => viewerQueryKey(generation, "steward", "memories"),
  /** 一份问题报告：对话里的卡片与待处理页共用。 */
  report: (generation: number, id: string) => viewerQueryKey(generation, "steward", "report", id),
  /** 一个回答里引用的对象（key 是排好序的请求体）。 */
  references: (generation: number, key: string) => viewerQueryKey(generation, "steward", "references", key),
};
