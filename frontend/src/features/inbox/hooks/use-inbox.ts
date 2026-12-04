import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useCachedCount } from "../../../shared/lib/use-cached-count";
import { useViewerScope } from "../../auth";
import { fetchInbox } from "../api/endpoints";
import type { DoneCategory, InboxPageDTO, InboxView, OpenCategory } from "../api/decoders";
import { inboxKeys } from "../query-keys";

/** 一页列表：换页、换类别时保留上一页（placeholder），处理之后整体重读。 */
export function useInbox(params: { view: InboxView; category: OpenCategory | DoneCategory | undefined; page: number }) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: inboxKeys.page(generation, { view: params.view, category: params.category ?? null, page: params.page }),
    queryFn: ({ signal }) => fetchInbox({ ...params, signal }),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
}

const openOf = (page: InboxPageDTO) => page.summary.open.all;

/** 侧栏与“我的”页的待处理数：取自本会话已读到的任一页（summary 不随筛选与分页变化）；没读过时为 null。 */
export function useCachedInboxCount(): number | null {
  const { generation } = useViewerScope();
  return useCachedCount(inboxKeys.all(generation), openOf);
}
