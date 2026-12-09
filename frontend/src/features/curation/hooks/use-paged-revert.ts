import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useRef, useState } from "react";
import type { ApiResponse } from "../../../shared/api";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import { governanceKeys } from "../../governance";
import { curationKeys } from "../query-keys";

/** count 是累计的计数（撤掉的修正次数或至少撤掉一项的发行数，由调用方决定）。 */
export type PagedRevertState =
  | { phase: "idle" }
  | { phase: "running"; count: number }
  | {
      phase: "done";
      /** 中途重试过时是下限（重试之前已撤掉、响应丢失的那段不计入）。 */
      count: number;
      atLeast: boolean;
      /** 按 operation_id 去重后的跳过项。 */
      skipped: { operationId: string; code: string }[];
    }
  | { phase: "interrupted"; count: number; error: unknown };

type Page = { skipped: readonly { operation_id: string; code: string }[]; next_cursor: string | null };
type Progress<T> = { target: T; key: string; cursor: string | null; count: number; skipped: Map<string, string>; retried: boolean };

/**
 * 分段撤销：各段用同一个幂等键与目标，带上一段的游标，直到游标为空；游标没有前进时停止（防止服务器异常时无限循环）。
 * 网络失败或结果不确定时停在 interrupted，`resume` 用同一个键与当前游标继续（同键重放不会重复撤销）。
 * 完成后让自动整理与操作记录的查询失效，再调用 app 传入的 refresh（目录与详情也会变）。
 */
export function usePagedRevert<T, P extends Page>(
  request: (target: T, cursor: string | null, idempotencyKey: string) => Promise<ApiResponse<P>>,
  counted: (page: P) => number,
  refresh: () => void,
) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const [state, setState] = useState<PagedRevertState>({ phase: "idle" });
  const progress = useRef<Progress<T> | null>(null);

  const run = useCallback(async () => {
    const current = progress.current;
    if (current === null) return;
    setState({ phase: "running", count: current.count });
    try {
      for (;;) {
        const response = await request(current.target, current.cursor, current.key);
        current.count += counted(response.data);
        for (const item of response.data.skipped) current.skipped.set(item.operation_id, item.code);
        const next = response.data.next_cursor;
        if (next === null || next === current.cursor) break;
        current.cursor = next;
        if (!scope.isCurrent()) return;
        setState({ phase: "running", count: current.count });
      }
      if (!scope.isCurrent()) return;
      setState({ phase: "done", count: current.count, atLeast: current.retried, skipped: [...current.skipped].map(([operationId, code]) => ({ operationId, code })) });
    } catch (error) {
      if (!scope.isCurrent()) return;
      current.retried = true;
      setState({ phase: "interrupted", count: current.count, error });
    } finally {
      if (scope.isCurrent()) {
        void queryClient.invalidateQueries({ queryKey: curationKeys.all(scope.generation) });
        void queryClient.invalidateQueries({ queryKey: governanceKeys.all(scope.generation) });
        refresh();
      }
    }
  }, [queryClient, refresh, scope, request, counted]);

  const start = useCallback(
    (target: T) => {
      progress.current = { target, key: newIdempotencyKey(), cursor: null, count: 0, skipped: new Map(), retried: false };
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
