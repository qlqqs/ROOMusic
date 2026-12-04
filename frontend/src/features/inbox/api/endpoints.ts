import type { ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import { decodeInboxPage, type DoneCategory, type InboxPageDTO, type InboxView, type OpenCategory } from "./decoders";

export const INBOX_PAGE_SIZE = 50;

export type InboxListParams = {
  view: InboxView;
  category: OpenCategory | DoneCategory | undefined;
  page: number;
  signal?: AbortSignal | undefined;
};

/** 待处理页的列表（仅管理员）：一个对象一行，另带两个视图各类别的对象数。 */
export function fetchInbox(params: InboxListParams): Promise<ApiResponse<InboxPageDTO>> {
  const query = new URLSearchParams({ view: params.view, page: String(params.page), page_size: String(INBOX_PAGE_SIZE) });
  if (params.category !== undefined) query.set("category", params.category);
  return apiRequest({ method: "GET", path: `/api/v1/admin/inbox?${query}`, signal: params.signal }, decodeInboxPage);
}
