import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useViewerScope } from "../../auth";
import type { SubsonicApiKeyDTO } from "../api/decoders";
import { createSubsonicApiKey, fetchSubsonicApiKeys, revealSubsonicApiKey, revokeSubsonicApiKey } from "../api/endpoints";
import { subsonicKeys } from "../query-keys";

/** 本人的 API 密钥列表（不含明文）。 */
export function useSubsonicApiKeys() {
  const { generation } = useViewerScope();
  return useQuery({ queryKey: subsonicKeys.apiKeys(generation), queryFn: ({ signal }) => fetchSubsonicApiKeys(signal), select: (response) => response.data.items });
}

/** 生成：明文只在返回值里，留在调用方的组件状态中，不进查询缓存。无论成败都刷新列表。 */
export function useCreateSubsonicApiKey() {
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  return useMutation({
    mutationFn: async (name: string) => (await createSubsonicApiKey(name)).data,
    onSettled: () => queryClient.invalidateQueries({ queryKey: subsonicKeys.apiKeys(generation) }),
  });
}

/** 取回明文：每次复制都现取，不缓存；密钥已被吊销（404）时刷新列表。 */
export function useRevealSubsonicApiKey() {
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  return useMutation({
    mutationFn: async (key: Pick<SubsonicApiKeyDTO, "id" | "name">) => (await revealSubsonicApiKey(key.id)).data.secret,
    onError: () => queryClient.invalidateQueries({ queryKey: subsonicKeys.apiKeys(generation) }),
  });
}

/** 吊销：结果不确定时刷新列表即可核对。 */
export function useRevokeSubsonicApiKey() {
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  return useMutation({
    mutationFn: async (key: Pick<SubsonicApiKeyDTO, "id" | "name">) => {
      await revokeSubsonicApiKey(key.id);
    },
    onSettled: () => queryClient.invalidateQueries({ queryKey: subsonicKeys.apiKeys(generation) }),
  });
}

/** 改密之后服务端作废了这个账号的全部密钥：重读列表。 */
export function useRefreshApiKeys(): () => void {
  const queryClient = useQueryClient();
  const { generation } = useViewerScope();
  return () => void queryClient.invalidateQueries({ queryKey: subsonicKeys.apiKeys(generation) });
}
