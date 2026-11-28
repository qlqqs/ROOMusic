import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import type { BatchRevertDTO } from "../api/decoders";
import { fetchOperationGroups, fetchOperations, revertOperationBatch } from "../api/endpoints";
import { governanceKeys } from "../query-keys";

/** 操作记录页每页的条数（后端默认 50，上限 100）；显式传给后端，不依赖它的默认值。 */
export const OPERATION_PAGE_SIZE = 20;
/** 专辑详情里“修改记录”只显示这个版本最近的几条。 */
export const RELEASE_HISTORY_LIMIT = 5;

/** 操作记录的自动整理筛选：只看自动整理、来自某个源、某一批。 */
export type CurationFilter = { source?: "curation" | undefined; provider?: string | undefined; batchId?: string | undefined };

type OperationsOptions = {
  /** 只看这个发行的记录；undefined 是全部。 */
  releaseId?: string | undefined;
  /** 只看这张专辑的记录（默认版本的设定等）；与 releaseId 同时给出时取并集。 */
  groupId?: string | undefined;
  /** 只看这位艺人的记录（M5 ⑤）。 */
  artistId?: string | undefined;
  /** 自动整理的筛选（与目标筛选之间是“并且”）。 */
  curation?: CurationFilter | undefined;
  page: number;
  pageSize: number;
};

/**
 * 操作记录的一页（仅管理员；非管理员不应调用，后端会拒绝）。翻页时保留上一页的数据直到新一页到达，表格不会闪空。
 * 记录与“能不能撤销”要反映服务器当前的状态：自己的修改与撤销之后由命令让 governance 的全部查询失效，
 * 别的管理员的修改靠每次打开都重新读取（staleTime 为 0，先显示缓存、随即刷新），不沿用全局的 30 秒新鲜期。
 */
export function useOperations({ releaseId, groupId, artistId, curation, page, pageSize }: OperationsOptions) {
  const { generation } = useViewerScope();
  const source = curation?.source;
  const provider = curation?.provider;
  const batchId = curation?.batchId;
  return useQuery({
    queryKey: governanceKeys.operationPage(generation, {
      releaseId: releaseId ?? null,
      groupId: groupId ?? null,
      artistId: artistId ?? null,
      source: source ?? null,
      provider: provider ?? null,
      batchId: batchId ?? null,
      page,
      pageSize,
    }),
    queryFn: ({ signal }) => fetchOperations({ page, pageSize, releaseId, groupId, artistId, source, provider, batchId, signal }),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
}

/** 专辑详情的修改记录一次读几组：一批算一组。更早的在操作记录页。 */
export const RELEASE_HISTORY_GROUP_LIMIT = 8;

/** 专辑详情的修改记录（管理员）：这个版本与这张专辑的记录按批合并，最新的组在前。 */
export function useOperationGroups(releaseId: string, groupId: string) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: governanceKeys.operationGroups(generation, releaseId, groupId),
    staleTime: 0,
    queryFn: ({ signal }) => fetchOperationGroups({ releaseId, groupId, limit: RELEASE_HISTORY_GROUP_LIMIT, signal }),
    select: (response) => response.data,
  });
}

/**
 * 撤销一批里这个版本的修改：按游标一段段撤到底，合计撤了几条、跳过几条（之后又被改过的不动）。
 * 无论成败都刷新操作记录与页面数据，界面显示服务器当前的状态。
 */
export function useRevertOperationBatch(releaseId: string, refresh: () => void) {
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  return useMutation({
    mutationFn: async (batchId: string) => {
      let cursor: string | null = null;
      let reverted = 0;
      let skipped = 0;
      do {
        const { data }: { data: BatchRevertDTO } = await revertOperationBatch(batchId, releaseId, cursor, newIdempotencyKey());
        reverted += data.reverted;
        skipped += data.skipped.length;
        cursor = data.next_cursor;
      } while (cursor !== null);
      return { reverted, skipped };
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: governanceKeys.all(generation) });
      refresh();
    },
  });
}
