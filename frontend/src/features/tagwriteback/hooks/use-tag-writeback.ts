import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { useViewerScope, viewerQueryKey } from "../../auth";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import type { TagRunDTO } from "../api/decoders";
import { cancelTagRun, fetchTagLatest, fetchTagReleasePreview, fetchTagReleaseState, fetchTagRun, fetchTagSummary, startTagRun, type TagScope } from "../api/endpoints";

export const tagWritebackKeys = {
  all: (generation: number) => viewerQueryKey(generation, "tag-writeback"),
  latest: (generation: number) => viewerQueryKey(generation, "tag-writeback", "latest"),
  release: (generation: number, id: string) => viewerQueryKey(generation, "tag-writeback", "release", id),
  releaseStates: (generation: number) => viewerQueryKey(generation, "tag-writeback", "release-state"),
  releaseState: (generation: number, id: string) => viewerQueryKey(generation, "tag-writeback", "release-state", id),
  summary: (generation: number, scope: TagScope) => viewerQueryKey(generation, "tag-writeback", "summary", JSON.stringify(scope)),
};

/** 运行中轮询的间隔：文件按批写入，一批通常一两秒。 */
const runningInterval = 2000;

/** 一张专辑的写入预览（会读这张专辑的文件）：只在对话框打开时读，每次打开都重新读。 */
export function useTagReleasePreview(releaseId: string, enabled: boolean) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: tagWritebackKeys.release(generation, releaseId),
    queryFn: ({ signal }) => fetchTagReleasePreview(releaseId, signal),
    select: (response) => response.data,
    enabled,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

/** 一张专辑写过没有、能恢复几个文件：只查数据库，专辑页打开时读，决定菜单里有没有“恢复原标签”。 */
export function useTagReleaseState(releaseId: string) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: tagWritebackKeys.releaseState(generation, releaseId),
    queryFn: ({ signal }) => fetchTagReleaseState(releaseId, signal),
    select: (response) => response.data,
  });
}

/** 范围汇总（只读数据库）：汇总对话框打开时读，每次打开都重新读。 */
export function useTagSummary(scope: TagScope | null) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: tagWritebackKeys.summary(generation, scope ?? { type: "library" }),
    queryFn: ({ signal }) => fetchTagSummary(scope ?? { type: "library" }, signal),
    select: (response) => response.data,
    enabled: scope !== null,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

/** 正在运行的一次与最近一批（整库、目录、筛选）的结果；有在跑的时轮询。 */
export function useTagLatest() {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: tagWritebackKeys.latest(generation),
    queryFn: ({ signal }) => fetchTagLatest(signal),
    select: (response) => response.data,
    refetchInterval: (query) => (query.state.data?.data.current == null ? false : runningInterval),
  });
}

/**
 * 开始一次写入或恢复：同一个意图（种类加范围）重试时沿用同一个请求键，成功后换新的；结束后刷新写入相关的读数。
 */
export function useStartTagRun() {
  const cache = useQueryClient();
  const scope = useViewerScope();
  const keys = useRef(new Map<string, string>());
  return useMutation({
    mutationFn: ({ kind, target }: { kind: "write" | "restore"; target: TagScope }) => {
      const name = JSON.stringify([kind, target]);
      const key = keys.current.get(name) ?? newIdempotencyKey();
      keys.current.set(name, key);
      return startTagRun(kind, target, key);
    },
    onSuccess: (_, { kind, target }) => {
      keys.current.delete(JSON.stringify([kind, target]));
      if (scope.isCurrent()) void cache.invalidateQueries({ queryKey: tagWritebackKeys.latest(scope.generation) });
    },
  });
}

export function useCancelTagRun() {
  const cache = useQueryClient();
  const scope = useViewerScope();
  return useMutation({
    mutationFn: (runId: string) => cancelTagRun(runId),
    onSettled: () => {
      if (scope.isCurrent()) void cache.invalidateQueries({ queryKey: tagWritebackKeys.all(scope.generation) });
    },
  });
}

/** 跟踪进度时连续读不到的次数上限（约一分钟）：超过后不再跟踪，写入仍在后台进行。 */
const maxTrackingFailures = 30;

/** 跟踪中断：运行已经开始，只是读不到进度。界面据此说“写入仍在后台进行”，而不是“无法开始”。 */
export class TrackingLostError extends Error {
  constructor(cause: unknown) {
    super("tag writeback progress unavailable", { cause });
    this.name = "TrackingLostError";
  }
}

/**
 * 开始一次写入或恢复并跟到结束（单张专辑用）：进行中的状态放在 active 里（等扫描时有原因），结束后调用 onFinished 并刷新各专辑写没写过。
 * onFinished 的第二个参数按这次写入恢复（结果提示里的“恢复”用），同样跟到结束。跟随在 mutation 里进行，离开页面也会跟到结束，结果照样弹出；
 * 读进度偶尔失败只重试读取，连续失败才抛 TrackingLostError；切换了登录用户就停止跟踪，不再弹出旧用户的结果。
 */
export function useFollowedTagRun(onFinished: (run: TagRunDTO, restore: (runId: string) => void) => void) {
  const cache = useQueryClient();
  const scope = useViewerScope();
  const keys = useRef(new Map<string, string>());
  const [active, setActive] = useState<TagRunDTO | null>(null);
  const follow = useRef<(runId: string) => void>(() => undefined);
  const mutation = useMutation({
    mutationFn: async ({ kind, target }: { kind: "write" | "restore"; target: TagScope }): Promise<TagRunDTO | null> => {
      const name = JSON.stringify([kind, target]);
      const key = keys.current.get(name) ?? newIdempotencyKey();
      keys.current.set(name, key);
      let run = (await startTagRun(kind, target, key)).data.run;
      keys.current.delete(name);
      setActive(run);
      let failures = 0;
      while (run.state === "running") {
        await new Promise((resolve) => setTimeout(resolve, runningInterval));
        if (!scope.isCurrent()) return null;
        try {
          run = (await fetchTagRun(run.id)).data.run;
          failures = 0;
          setActive(run);
        } catch (error) {
          failures += 1;
          if (failures >= maxTrackingFailures) throw new TrackingLostError(error);
        }
      }
      return run;
    },
    onSuccess: (run) => {
      if (run === null || !scope.isCurrent()) return;
      onFinished(run, (runId) => follow.current(runId));
      void cache.invalidateQueries({ queryKey: tagWritebackKeys.latest(scope.generation) });
      // 按某次写入恢复时范围里没有专辑 ID，各专辑写没写过一起刷新（只查数据库）。
      void cache.invalidateQueries({ queryKey: tagWritebackKeys.releaseStates(scope.generation) });
    },
    onSettled: () => setActive(null),
  });
  const { mutate } = mutation;
  useEffect(() => {
    follow.current = (runId) => mutate({ kind: "restore", target: { type: "run", run_id: runId } });
  }, [mutate]);
  return { ...mutation, active };
}
