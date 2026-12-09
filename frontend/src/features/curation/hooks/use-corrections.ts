import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import { governanceKeys } from "../../governance";
import { fetchCorrectionSummary, fetchCorrections, refillCorrection, retryCorrections, revertCorrections, type CorrectionRevertTarget } from "../api/endpoints";
import type { CorrectionRevertDTO, CorrectionState } from "../api/decoders";
import { curationKeys } from "../query-keys";
import { usePagedRevert } from "./use-paged-revert";

export const CORRECTION_PAGE_SIZE = 20;

/** 模型修正过的发行的一页（外部匹配页的“模型修正”）：state 是生效中（至少一项仍生效）或已不再生效；summary 两边都数。 */
export function useCorrections(page: number, state: CorrectionState) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: curationKeys.correctionPage(generation, state, page),
    queryFn: ({ signal }) => fetchCorrections(page, CORRECTION_PAGE_SIZE, signal, state),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
}

/**
 * 仍生效的修正总数（设置 › 自动整理的“模型修正”一行）。打开时读取一次；撤销会让它随 corrections 一起失效；
 * pending 是进度里待修正与正在修正的目录数，从有到无（一轮修正结束）时重读。
 */
export function useCorrectionSummary(pending: number) {
  const { generation } = useViewerScope();
  const queryClient = useQueryClient();
  const busy = useRef(pending > 0);
  useEffect(() => {
    if (busy.current && pending === 0) void queryClient.invalidateQueries({ queryKey: curationKeys.correctionSummary(generation) });
    busy.current = pending > 0;
  }, [pending, generation, queryClient]);
  return useQuery({
    queryKey: curationKeys.correctionSummary(generation),
    queryFn: ({ signal }) => fetchCorrectionSummary(signal),
    select: (response) => response.data,
  });
}

/** 一张发行生效中的模型修正（已处理详情）。 */
export function useReleaseCorrections(releaseId: string) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: [...curationKeys.correctionPage(generation, "active", 1), releaseId],
    queryFn: ({ signal }) => fetchCorrections(1, CORRECTION_PAGE_SIZE, signal, "active", releaseId),
    select: (response) => response.data.items.find((item) => item.release_id === releaseId) ?? null,
    staleTime: 0,
  });
}

/** 写入成功后，整理的各项查询与操作记录都要重读；目录与详情也会变，由调用方的 refresh 处理。 */
function useInvalidate(refresh?: () => void) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return () => {
    if (!scope.isCurrent()) return;
    void queryClient.invalidateQueries({ queryKey: curationKeys.all(scope.generation) });
    void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
    refresh?.();
  };
}

/**
 * 撤销模型修正（全部或一张发行）。一次确认用同一个幂等键：网络失败后再点同一次确认会重放，不会重复撤销；
 * 换目标（或成功之后再撤）换新键。
 */
export function useRevertCorrections(refresh?: () => void) {
  const invalidate = useInvalidate(refresh);
  const [key, setKey] = useState(newIdempotencyKey);
  const mutation = useMutation({
    mutationFn: (target: CorrectionRevertTarget) => revertCorrections(target, null, key),
    onSuccess: () => setKey(newIdempotencyKey()),
    onSettled: invalidate,
  });
  return { ...mutation, renew: () => setKey(newIdempotencyKey()) };
}

const revertedCount = (page: CorrectionRevertDTO) => page.reverted;

/** 撤销全部模型修正：分页进行，count 是撤掉的修正次数；分段、续撤与失效见 usePagedRevert。 */
export function useRevertAllCorrections(refresh: () => void) {
  return usePagedRevert(revertCorrections, revertedCount, refresh);
}

/** 把搁置的目录范围放回待修正（同时解除拒绝率暂停）。 */
export function useRetryCorrections() {
  const invalidate = useInvalidate();
  return useMutation({ mutationFn: () => retryCorrections(newIdempotencyKey()), onSettled: invalidate });
}

/** 重新修正一张发行所在的目录范围。 */
export function useRefillCorrection() {
  const invalidate = useInvalidate();
  return useMutation({ mutationFn: (releaseId: string) => refillCorrection(releaseId, newIdempotencyKey()), onSettled: invalidate });
}
