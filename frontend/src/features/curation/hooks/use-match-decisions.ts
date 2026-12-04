import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef } from "react";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import { revertOperation } from "../../governance";
import { adoptMusicBrainzName, adoptMusicBrainzNames, applyExternalMatch, dismissMatchConflict, dismissReleaseSources, fetchPluginCandidates, type ExternalPick, fetchCurationConflicts, fetchCurationUnmatched, previewExternalMatch, selectMatchCandidate, fetchShelvedItems, retryCuration } from "../api/endpoints";
import type { ConflictCategory, ConflictState } from "../api/decoders";
import { curationKeys } from "../query-keys";

/** 有冲突的专辑一页的条数。 */
export const CONFLICT_PAGE_SIZE = 20;

/** 有冲突的专辑一页（外部匹配页）：category 为 undefined 时是全部；state 是待处理（默认）或已确认不对应；summary 不随类别与分页变化。 */
export function useCurationConflicts(page: number, category?: ConflictCategory, state: ConflictState = "open") {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: curationKeys.conflictPage(generation, state, category ?? "all", page),
    queryFn: ({ signal }) => fetchCurationConflicts(page, CONFLICT_PAGE_SIZE, signal, category, state),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
}

/** 未匹配的专辑一页（外部匹配页）：state 是待处理（默认）或已确认不对应；summary 不随分页与状态变化，标签上的数目也从这里取。 */
export function useCurationUnmatched(page: number, state: ConflictState = "open") {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: curationKeys.unmatchedPage(generation, state, page),
    queryFn: ({ signal }) => fetchCurationUnmatched(page, CONFLICT_PAGE_SIZE, signal, state),
    select: (response) => response.data,
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
}

/**
 * 挑一张候选：同一次挑选用同一个幂等键（失败后点同一张重试仍是同一个键），成功后有冲突的列表、这一张的结论与进度重新读取，
 * refresh 让专辑与目录跟着更新（由 app 提供）。
 */
export function useSelectMatchCandidate(releaseId: string, refresh: () => void) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const keys = useRef(new Map<string, string>());
  return useMutation({
    mutationFn: (choice: { source: string; snapshotId: string; externalId: string }) => {
      const id = `${choice.snapshotId}/${choice.externalId}`;
      const key = keys.current.get(id) ?? newIdempotencyKey();
      keys.current.set(id, key);
      return selectMatchCandidate(releaseId, choice, key);
    },
    onSuccess: () => {
      refresh();
      if (!scope.isCurrent()) return;
      void queryClient.invalidateQueries({ queryKey: curationKeys.conflicts(scope.generation) });
      void queryClient.invalidateQueries({ queryKey: curationKeys.matchResults(scope.generation, releaseId) });
      void queryClient.invalidateQueries({ queryKey: curationKeys.progress(scope.generation) });
    },
  });
}

/** 冲突或未匹配处理之后要重读的：两个列表（含已忽略）、这一张的结论与进度；refresh 让专辑与目录跟着更新。 */
function useConflictSettled(releaseId: string, refresh: () => void) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return () => {
    refresh();
    if (!scope.isCurrent()) return;
    void queryClient.invalidateQueries({ queryKey: curationKeys.conflicts(scope.generation) });
    void queryClient.invalidateQueries({ queryKey: curationKeys.unmatched(scope.generation) });
    void queryClient.invalidateQueries({ queryKey: curationKeys.matchResults(scope.generation, releaseId) });
    void queryClient.invalidateQueries({ queryKey: curationKeys.progress(scope.generation) });
  };
}

/**
 * 外部编号点名：先预览（外部专辑与会改动的字段），确认后写入。同一个编号的写入沿用同一个幂等键。
 * 预览与写入各是一个 mutation：预览不改数据，失败可以直接再点。
 */
export function useExternalMatch(releaseId: string, refresh: () => void) {
  const settled = useConflictSettled(releaseId, refresh);
  const keys = useRef(new Map<string, string>());
  const preview = useMutation({ mutationFn: (pick: ExternalPick) => previewExternalMatch(releaseId, pick).then((response) => response.data) });
  const apply = useMutation({
    mutationFn: (pick: ExternalPick) => {
      const id = `${pick.source}/${pick.externalId}`;
      const key = keys.current.get(id) ?? newIdempotencyKey();
      keys.current.set(id, key);
      return applyExternalMatch(releaseId, pick, key).then((response) => response.data);
    },
    onSuccess: settled,
  });
  return { preview, apply };
}

/** 确认都不匹配（整张专辑的所有来源）：同一个理由沿用同一个幂等键。 */
export function useDismissReleaseSources(releaseId: string, refresh: () => void) {
  const settled = useConflictSettled(releaseId, refresh);
  const key = useRef<{ reason: string; key: string } | null>(null);
  return useMutation({
    mutationFn: (reason: string) => {
      if (key.current?.reason !== reason) key.current = { reason, key: newIdempotencyKey() };
      return dismissReleaseSources(releaseId, reason, key.current.key).then((response) => response.data);
    },
    onSuccess: settled,
  });
}

/** 按名字搜一个插件的候选：展开时才读；每次展开都重新搜。 */
export function usePluginCandidates(releaseId: string, source: string, enabled: boolean) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: [...curationKeys.matchResults(generation, releaseId), "plugin-candidates", source],
    queryFn: ({ signal }) => fetchPluginCandidates(releaseId, source, signal),
    select: (response) => response.data,
    enabled,
    staleTime: 0,
    gcTime: 0,
  });
}

export function useDismissConflict(releaseId: string, refresh: () => void) {
  const settled = useConflictSettled(releaseId, refresh);
  const key = useRef<{ body: string; key: string } | null>(null);
  return useMutation({
    mutationFn: (dismissal: { source: string; snapshotId: string | null; fileDigest?: string; reason: string }) => {
      const body = JSON.stringify(dismissal);
      if (key.current?.body !== body) key.current = { body, key: newIdempotencyKey() };
      return dismissMatchConflict(releaseId, dismissal, key.current.key).then((response) => response.data);
    },
    onSuccess: settled,
  });
}

/** 撤销确认不对应（撤销那次操作）：发行回到有冲突或未匹配的列表。 */
export function useUndoDismissal(releaseId: string, refresh: () => void) {
  const settled = useConflictSettled(releaseId, refresh);
  const keys = useRef(new Map<string, string>());
  return useMutation({
    mutationFn: (operationId: string) => {
      const key = keys.current.get(operationId) ?? newIdempotencyKey();
      keys.current.set(operationId, key);
      return revertOperation(operationId, key);
    },
    onSuccess: settled,
  });
}

/** 一键采用 MusicBrainz 的写法；成功后 refresh 重读专辑（由 app 提供）。 */
export function useAdoptMusicBrainzName(releaseId: string, refresh: () => void) {
  return useMutation({
    mutationFn: (name: { targetId: string; field: string; basisOperationId: string; revision: number }) => adoptMusicBrainzName(releaseId, name, newIdempotencyKey()),
    onSuccess: () => refresh(),
  });
}

/** 采用一行的 MusicBrainz 写法：一项走单条接口，多项走整组接口（同一批，可整批撤销）。 */
export function useAdoptMusicBrainzNames(releaseId: string, refresh: () => void) {
  return useMutation({
    mutationFn: (names: readonly { targetId: string; field: string; basisOperationId: string; revision: number }[]) => {
      const [only] = names;
      return names.length === 1 && only !== undefined ? adoptMusicBrainzName(releaseId, only, newIdempotencyKey()) : adoptMusicBrainzNames(releaseId, names, newIdempotencyKey());
    },
    onSuccess: () => refresh(),
  });
}

export function useShelvedItems(page: number) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: [...curationKeys.all(generation), "shelved", page],
    queryFn: ({ signal }) => fetchShelvedItems(page, signal),
    select: (response) => response.data,
    staleTime: 0,
  });
}

export function useRetryCuration() {
  const cache = useQueryClient();
  const scope = useViewerScope();
  const keys = useRef(new Map<string, string>());
  return useMutation({
    mutationFn: (target: string) => {
      const key = keys.current.get(target) ?? newIdempotencyKey();
      keys.current.set(target, key);
      return retryCuration(target, key);
    },
    onSuccess: (_, target) => {
      keys.current.delete(target);
      if (scope.isCurrent()) {
        void cache.invalidateQueries({ queryKey: curationKeys.progress(scope.generation) });
        void cache.invalidateQueries({ queryKey: [...curationKeys.all(scope.generation), "shelved"] });
      }
    },
  });
}
