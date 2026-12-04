import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef } from "react";
import { useViewerScope } from "../../auth";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import type { CurationSettingsDTO, RedoRunMode } from "../api/decoders";
import { cancelRedoRun, fetchRedoPreview, redoCorrections, redoJudgements, requeryAll, startRedoRun } from "../api/endpoints";
import { curationKeys } from "../query-keys";
import { redoFlow, type RedoFlow } from "../redo-flow";
import { useCurationProgress } from "./use-curation";

/** 进行中的全库重扫在流程条与全库处理表上的落点（共用整理进度的读取与轮询）；没有在跑的为 null。 */
export function useRedoFlow(settings?: CurationSettingsDTO): RedoFlow | null {
  return redoFlow(useCurationProgress(settings).data?.redo_run);
}

/** 全部重做的确认框打开时读数量（不轮询）；每次打开都重新读。 */
export function useRedoPreview(enabled: boolean) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: curationKeys.redoPreview(generation),
    queryFn: ({ signal }) => fetchRedoPreview(signal),
    select: (response) => response.data,
    enabled,
    staleTime: 0,
  });
}

/**
 * 全库重做的写请求：同一个目标（方式）重试时沿用同一个幂等键，成功后换新的；结束后刷新整理的读数（进度、各列表）。
 */
function useRedoMutation<T, R>(send: (target: T, key: string) => Promise<R>, keyOf: (target: T) => string) {
  const cache = useQueryClient();
  const scope = useViewerScope();
  const keys = useRef(new Map<string, string>());
  return useMutation({
    mutationFn: (target: T) => {
      const name = keyOf(target);
      const key = keys.current.get(name) ?? newIdempotencyKey();
      keys.current.set(name, key);
      return send(target, key);
    },
    onSuccess: (_, target) => keys.current.delete(keyOf(target)),
    onSettled: () => {
      if (scope.isCurrent()) void cache.invalidateQueries({ queryKey: curationKeys.all(scope.generation) });
    },
  });
}

export function useRedoCorrections() {
  return useRedoMutation((_: void, key: string) => redoCorrections(key), () => "corrections");
}

export function useRequeryAll() {
  return useRedoMutation((_: void, key: string) => requeryAll(key), () => "requery");
}

export function useRedoJudgements() {
  return useRedoMutation((mode: "unsettled" | "all", key: string) => redoJudgements(mode, key), (mode) => mode);
}

export function useStartRedoRun() {
  return useRedoMutation((mode: RedoRunMode, key: string) => startRedoRun(mode, key), (mode) => mode);
}

export function useCancelRedoRun() {
  return useRedoMutation((runId: string, key: string) => cancelRedoRun(runId, key), (runId) => runId);
}
