import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useRef, useState } from "react";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import { governanceKeys } from "../../governance";
import type { RelaxedScope } from "../api/decoders";
import { fetchRelaxedMatchCounts, fetchRelaxedMatches, revertRelaxedMatches } from "../api/endpoints";
import { curationKeys } from "../query-keys";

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

export type RelaxedRevertState =
  | { phase: "idle" }
  | { phase: "running"; releases: number }
  | {
      phase: "done";
      /** 至少撤掉一项的发行数；中途重试过时是下限（重试之前已撤掉、响应丢失的那段不计入）。 */
      releases: number;
      atLeast: boolean;
      /** 按 operation_id 去重后的跳过项。 */
      skipped: { operationId: string; code: string }[];
    }
  | { phase: "interrupted"; releases: number; error: unknown };

type Progress = { scope: RelaxedScope; key: string; cursor: string | null; releases: number; skipped: Map<string, string>; retried: boolean };

/**
 * 整批撤销放宽规则匹配：各段用同一个幂等键与范围，带上一段的游标，直到游标为空；游标没有前进时停止。
 * 网络失败或结果不确定时停在 interrupted，`resume` 用同一个键与当前游标继续（同键重放不会重复撤销）。
 * 完成后让自动整理与操作记录的查询失效，再调用 app 传入的 refresh（目录与详情也会变）。
 */
export function useRelaxedRevert(refresh: () => void) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const [state, setState] = useState<RelaxedRevertState>({ phase: "idle" });
  const progress = useRef<Progress | null>(null);

  const run = useCallback(async () => {
    const current = progress.current;
    if (current === null) return;
    setState({ phase: "running", releases: current.releases });
    try {
      for (;;) {
        const response = await revertRelaxedMatches(current.scope, current.cursor, current.key);
        current.releases += response.data.affected_releases;
        for (const item of response.data.skipped) current.skipped.set(item.operation_id, item.code);
        const next = response.data.next_cursor;
        if (next === null || next === current.cursor) break;
        current.cursor = next;
        if (!scope.isCurrent()) return;
        setState({ phase: "running", releases: current.releases });
      }
      if (!scope.isCurrent()) return;
      setState({ phase: "done", releases: current.releases, atLeast: current.retried, skipped: [...current.skipped].map(([operationId, code]) => ({ operationId, code })) });
    } catch (error) {
      if (!scope.isCurrent()) return;
      current.retried = true;
      setState({ phase: "interrupted", releases: current.releases, error });
    } finally {
      if (scope.isCurrent()) {
        void queryClient.invalidateQueries({ queryKey: curationKeys.all(scope.generation) });
        void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
        refresh();
      }
    }
  }, [queryClient, refresh, scope]);

  const start = useCallback(
    (target: RelaxedScope) => {
      progress.current = { scope: target, key: newIdempotencyKey(), cursor: null, releases: 0, skipped: new Map(), retried: false };
      void run();
    },
    [run],
  );
  const resume = useCallback(() => void run(), [run]);
  const reset = useCallback(() => {
    progress.current = null;
    setState({ phase: "idle" });
  }, []);
  return { state, start, resume, reset };
}
