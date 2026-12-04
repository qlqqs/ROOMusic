import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { useViewerScope } from "../../features/auth";
import { useArtistCommands, useReleaseCommands } from "../../features/governance";
import { inboxKeys, InboxView, type InboxSearch } from "../../features/inbox";
import { Page } from "../../shared/ui";
import { useArtistDataRefresh } from "./use-artist-refresh";
import { useReleaseDataRefresh } from "./use-release-refresh";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 待处理页不跟随归组与认领的移动：结果提示里的“打开这张专辑”带用户去看，页面本身留在原处。 */
function stayOnPage() {}

/**
 * 待处理（管理员，路由层 AdminGate 把关）：元数据、外部匹配、待认领与重复艺人合在一处，一个对象一行。
 * 任何处理之后重读这一页的列表，并刷新专辑或艺人相关的数据（目录、详情、搜索、歌词等）。视图、类别、页码与选中的对象都来自地址。
 */
export function InboxPage({ search }: { search: InboxSearch }) {
  const m = useMessages(routeMessages);
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  const releaseRefresh = useReleaseDataRefresh();
  const artistRefresh = useArtistDataRefresh();
  const refreshInbox = useCallback(() => queryClient.invalidateQueries({ queryKey: inboxKeys.all(generation) }), [queryClient, generation]);
  const refresh = useCallback(() => Promise.all([releaseRefresh(), refreshInbox()]), [releaseRefresh, refreshInbox]);
  const refreshArtists = useCallback(() => Promise.all([artistRefresh(), refreshInbox()]), [artistRefresh, refreshInbox]);
  const releaseCommands = useReleaseCommands({ refresh, onMoved: stayOnPage });
  const artistCommands = useArtistCommands({ refresh: refreshArtists });
  return (
    <Page title={m.inbox}>
      <InboxView search={search} releaseCommands={releaseCommands} artistCommands={artistCommands} refresh={refresh} />
    </Page>
  );
}
