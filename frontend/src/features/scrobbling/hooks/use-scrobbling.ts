import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { ApiResponse } from "../../../shared/api";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import type { ScrobblingStatusDTO } from "../api/decoders";
import {
  authorizeLastfm,
  completeLastfm,
  connectListenBrainz,
  disconnectScrobbling,
  fetchLastfmKey,
  fetchScrobblingStatus,
  saveLastfmKey,
  setListenBrainzPlaylistsPublic,
  type ScrobbleService,
} from "../api/endpoints";
import { scrobblingKeys } from "../query-keys";

export function useScrobblingStatus() {
  const { generation } = useViewerScope();
  return useQuery({ queryKey: scrobblingKeys.status(generation), queryFn: ({ signal }) => fetchScrobblingStatus(signal), select: (response) => response.data });
}

/** 写接口都返回改后的状态：直接写回缓存。每次提交一个新的幂等键。 */
function useStatusWrite<V>(write: (input: V, key: string) => Promise<ApiResponse<ScrobblingStatusDTO>>) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return useMutation({
    mutationFn: (input: V) => write(input, newIdempotencyKey()),
    onSuccess: async (response) => {
      if (!scope.isCurrent()) return;
      const key = scrobblingKeys.status(scope.generation);
      await queryClient.cancelQueries({ queryKey: key });
      queryClient.setQueryData(key, response);
    },
  });
}

export function useCompleteLastfm() {
  return useStatusWrite((input: { token: string; state: string }, key) => completeLastfm(input.token, input.state, key));
}

export function useConnectListenBrainz() {
  return useStatusWrite((input: { token: string; baseURL: string | null }, key) => connectListenBrainz(input.token, input.baseURL, key));
}

export function useSetPlaylistsPublic() {
  return useStatusWrite((playlistsPublic: boolean, key) => setListenBrainzPlaylistsPublic(playlistsPublic, key));
}

export function useDisconnectScrobbling() {
  return useStatusWrite((service: ScrobbleService, key) => disconnectScrobbling(service, key));
}

/** 取授权地址后整页跳到 Last.fm；回来时由设置页完成连接。 */
export function useAuthorizeLastfm() {
  return useMutation({
    mutationFn: () => authorizeLastfm(newIdempotencyKey()),
    onSuccess: (response) => window.location.assign(response.data.url),
  });
}

export function useLastfmKey(enabled: boolean) {
  const { generation } = useViewerScope();
  return useQuery({ queryKey: scrobblingKeys.lastfmKey(generation), queryFn: ({ signal }) => fetchLastfmKey(signal), select: (response) => response.data, enabled });
}

/** 设置或清除自定义密钥：结果写回密钥缓存；可用性和已有连接的状态随之变化，重读状态。 */
export function useSaveLastfmKey() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  return useMutation({
    mutationFn: (value: { apiKey: string; sharedSecret: string } | null) => saveLastfmKey(value, newIdempotencyKey()),
    onSuccess: async (response) => {
      if (!scope.isCurrent()) return;
      const key = scrobblingKeys.lastfmKey(scope.generation);
      await queryClient.cancelQueries({ queryKey: key });
      queryClient.setQueryData(key, response);
      void queryClient.invalidateQueries({ queryKey: scrobblingKeys.status(scope.generation) });
    },
  });
}
