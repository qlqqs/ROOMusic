import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import type { RelaxedRevertDTO, RelaxedScope } from "../api/decoders";
import { fetchRelaxedMatchCounts, fetchRelaxedMatches, revertRelaxedMatches } from "../api/endpoints";
import { curationKeys } from "../query-keys";
import { usePagedRevert, type PagedRevertState } from "./use-paged-revert";

export const RELAXED_PAGE_SIZE = 50;

export function useRelaxedMatchCounts() {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: curationKeys.relaxedCounts(generation),
    queryFn: ({ signal }) => fetchRelaxedMatchCounts(signal),
    select: (response) => response.data,
    staleTime: 0,
  });
}

export function useRelaxedMatches(scope: RelaxedScope, page: number) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: curationKeys.relaxedPage(generation, scope, page),
    queryFn: ({ signal }) => fetchRelaxedMatches(scope, page, RELAXED_PAGE_SIZE, signal),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
}

/** 一张发行生效中的放宽匹配（已处理详情）；没有时为 null。 */
export function useReleaseRelaxedMatch(releaseId: string) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: [...curationKeys.relaxedPage(generation, "all", 1), releaseId],
    queryFn: ({ signal }) => fetchRelaxedMatches("all", 1, RELAXED_PAGE_SIZE, signal, releaseId),
    select: (response) => response.data.items.find((item) => item.release_id === releaseId) ?? null,
    staleTime: 0,
  });
}

export type RelaxedRevertState = PagedRevertState;

const affectedReleases = (page: RelaxedRevertDTO) => page.affected_releases;

/** 整批撤销放宽规则匹配：count 是至少撤掉一项的发行数；分段、续撤与失效见 usePagedRevert。 */
export function useRelaxedRevert(refresh: () => void) {
  return usePagedRevert(revertRelaxedMatches, affectedReleases, refresh);
}
