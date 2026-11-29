import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import type { ArtistCandidateKind } from "../api/decoders";
import { fetchArtistCandidates } from "../api/endpoints";
import { governanceKeys } from "../query-keys";

/** “重复艺人”每页的条数（后端默认 50，上限 100）。 */
export const ARTIST_CANDIDATE_PAGE_SIZE = 20;

/**
 * 候选的一页（管理员）：kind 是名字相近（默认）、同一外部艺人或身份建议；ignored 为 true 时是已忽略的名字候选。合并、忽略、恢复之后随 governance 的全部查询一起失效，两个列表都重新读；
 * 每次打开都重新读（别的管理员可能已经处理过）。
 */
export function useArtistCandidates(page: number, ignored: boolean, kind: ArtistCandidateKind = "name") {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: governanceKeys.artistCandidatePage(generation, { page, pageSize: ARTIST_CANDIDATE_PAGE_SIZE, ignored, kind }),
    queryFn: ({ signal }) => fetchArtistCandidates({ page, pageSize: ARTIST_CANDIDATE_PAGE_SIZE, ignored, kind, signal }),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
}
