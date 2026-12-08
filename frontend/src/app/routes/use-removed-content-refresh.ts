import { useQueryClient } from "@tanstack/react-query";
import { useCallback } from "react";
import { useViewerScope } from "../../features/auth";
import { personalKeys } from "../../features/personal";
import { useArtistDataRefresh } from "./use-artist-refresh";
import { useReleaseDataRefresh } from "./use-release-refresh";

/**
 * 移除音乐目录之后要重新读取的缓存：其中的专辑与曲目连同收藏、评分、歌单条目和播放记录都已删除，
 * 所以专辑相关（目录、播放历史、扫描报告、搜索、歌词）、艺人相关（艺人页、播放器队列里的艺人链接）与本人的全部个人数据都要刷新。
 * 由 app 组合：library 不知道这些查询键。返回稳定的函数。
 */
export function useRemovedContentRefresh(): () => Promise<unknown> {
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  const refreshReleases = useReleaseDataRefresh();
  const refreshArtists = useArtistDataRefresh();
  return useCallback(
    () => Promise.all([refreshReleases(), refreshArtists(), queryClient.invalidateQueries({ queryKey: personalKeys.all(generation) })]),
    [refreshReleases, refreshArtists, queryClient, generation],
  );
}
