import { viewerQueryKey } from "../auth";

// 查询键以会话代次开头（见 auth 的 viewerQueryKey）。
export const inboxKeys = {
  /** 待处理页的全部列表：任何处理之后前缀失效。 */
  all: (generation: number) => viewerQueryKey(generation, "inbox"),
  /** 一页：视图、类别与页码在键里。 */
  page: (generation: number, filter: { view: "open" | "done"; category: string | null; page: number }) => viewerQueryKey(generation, "inbox", filter),
};
