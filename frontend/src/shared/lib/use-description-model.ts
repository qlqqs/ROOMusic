import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import type { DescriptionModelDTO } from "../api/media-text";
import type { ApiResponse } from "../api/request";

export type DescriptionModelControls = {
  status: DescriptionModelDTO | null;
  start: () => void;
  starting: boolean;
};

const ACTIVE = new Set<DescriptionModelDTO["state"]>(["queued", "running"]);

/**
 * 模型补全单项（艺人简介、专辑介绍共用；管理员）：读这一项的状态，排队或在写时每 15 秒重读；启动后用返回的状态更新缓存。
 * 状态从排队或在写变成别的（写好了、搁置了）时调 onSettled，由页面重读介绍。端点、查询键与失败提示由 feature 给。
 */
export function useDescriptionModel({
  queryKey,
  fetch,
  start,
  onSettled,
  onStartFailed,
}: {
  queryKey: readonly unknown[];
  fetch: (signal: AbortSignal) => Promise<ApiResponse<DescriptionModelDTO>>;
  start: () => Promise<ApiResponse<DescriptionModelDTO>>;
  onSettled: () => void;
  onStartFailed: (cause: unknown) => void;
}): DescriptionModelControls {
  const queryClient = useQueryClient();
  const query = useQuery({
    queryKey,
    queryFn: ({ signal }) => fetch(signal),
    select: (response) => response.data,
    refetchInterval: (current) => {
      const state = current.state.data?.data.state;
      return state !== undefined && ACTIVE.has(state) ? 15_000 : false;
    },
  });
  const mutation = useMutation({
    mutationFn: start,
    onSuccess: (response) => queryClient.setQueryData(queryKey, response),
    onError: onStartFailed,
  });
  const state = query.data?.state;
  const previous = useRef(state);
  useEffect(() => {
    const was = previous.current;
    previous.current = state;
    if (was !== undefined && state !== undefined && ACTIVE.has(was) && !ACTIVE.has(state)) onSettled();
  }, [state, onSettled]);
  return { status: query.data ?? null, start: () => mutation.mutate(), starting: mutation.isPending };
}
