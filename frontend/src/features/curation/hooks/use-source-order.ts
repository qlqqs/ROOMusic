import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ApiResponse } from "../../../shared/api";
import { useViewerScope } from "../../auth";
import { fetchSourceOrders, setSourceOrder, type SourceOrderCapability, type SourceOrderDTO } from "../api/source-order";
import { curationKeys } from "../query-keys";

type OrdersResponse = ApiResponse<{ items: SourceOrderDTO[] }>;

const MUTATION_KEY = ["curation-source-order"] as const;

/** 各能力的来源先后。 */
export function useSourceOrders() {
  const { generation } = useViewerScope();
  return useQuery({ queryKey: curationKeys.sourceOrder(generation), queryFn: ({ signal }) => fetchSourceOrders(signal), select: (response) => response.data.items });
}

/**
 * 调整一种能力的先后：先在界面上换好位置，再按顺序提交（同一个 mutation scope）。
 * 版本号在发送时从缓存里取，连续几次移动各自带上前一次返回的版本；失败（含 409 被别人改过）时重读服务器上的先后。
 */
export function useSetSourceOrder() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const key = curationKeys.sourceOrder(scope.generation);
  const write = (item: SourceOrderDTO) =>
    queryClient.setQueryData<OrdersResponse>(key, (current) =>
      current === undefined ? current : { ...current, data: { items: current.data.items.map((entry) => (entry.capability === item.capability ? item : entry)) } },
    );
  return useMutation({
    mutationKey: MUTATION_KEY,
    scope: { id: "curation-source-order" },
    mutationFn: ({ capability, sources }: { capability: SourceOrderCapability; sources: readonly string[] }) => {
      const version = queryClient.getQueryData<OrdersResponse>(key)?.data.items.find((item) => item.capability === capability)?.version ?? 0;
      return setSourceOrder(capability, version, sources);
    },
    onMutate: async ({ capability, sources }) => {
      if (!scope.isCurrent()) return;
      await queryClient.cancelQueries({ queryKey: key });
      const current = queryClient.getQueryData<OrdersResponse>(key)?.data.items.find((item) => item.capability === capability);
      if (current === undefined) return;
      const byId = new Map(current.sources.map((source) => [source.id, source]));
      write({ ...current, sources: sources.flatMap((id) => byId.get(id) ?? []) });
    },
    onSuccess: (response) => {
      if (!scope.isCurrent()) return;
      // 后面还有排队的移动时只记新版本，界面保持已经换好的位置，避免闪回中间状态。
      if (queryClient.isMutating({ mutationKey: MUTATION_KEY }) > 1) {
        const current = queryClient.getQueryData<OrdersResponse>(key)?.data.items.find((item) => item.capability === response.data.capability);
        if (current !== undefined) write({ ...current, version: response.data.version });
        return;
      }
      write(response.data);
    },
    onError: () => {
      if (scope.isCurrent()) void queryClient.invalidateQueries({ queryKey: key });
    },
  });
}
