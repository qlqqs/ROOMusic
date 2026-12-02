import type { ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import { decodeLastfmAuthorize, decodeLastfmKey, decodeScrobblingStatus, type LastfmKeyDTO, type ScrobblingStatusDTO } from "./decoders";

const member = "/api/v1/me/scrobbling";
const keyPath = "/api/v1/admin/scrobbling/lastfm-key";

export type ScrobbleService = "lastfm" | "listenbrainz";

export function fetchScrobblingStatus(signal?: AbortSignal): Promise<ApiResponse<ScrobblingStatusDTO>> {
  return apiRequest({ method: "GET", path: member, signal }, decodeScrobblingStatus);
}

/** 取 Last.fm 授权地址；没有应用密钥时 409 lastfm_unavailable。 */
export function authorizeLastfm(idempotencyKey: string): Promise<ApiResponse<{ url: string }>> {
  return apiRequest({ method: "POST", path: `${member}/lastfm/authorize`, idempotencyKey }, decodeLastfmAuthorize);
}

/** 授权回来后用 token 换会话；state 被改或过期 400 invalid_state，对方拒绝 400 invalid_credential。 */
export function completeLastfm(token: string, state: string, idempotencyKey: string): Promise<ApiResponse<ScrobblingStatusDTO>> {
  return apiRequest({ method: "POST", path: `${member}/lastfm/complete`, body: { token, state }, idempotencyKey }, decodeScrobblingStatus);
}

/** 连接 ListenBrainz：服务器先校验令牌。令牌无效 400 invalid_credential，地址不在放行范围 403 address_not_allowed。 */
export function connectListenBrainz(token: string, baseURL: string | null, idempotencyKey: string): Promise<ApiResponse<ScrobblingStatusDTO>> {
  return apiRequest(
    { method: "PUT", path: `${member}/listenbrainz`, body: baseURL === null ? { token } : { token, base_url: baseURL }, idempotencyKey },
    decodeScrobblingStatus,
  );
}

/** 同步过去的 ListenBrainz 歌单公开还是私有；改后所有已同步的歌单跟着改。未连接 409 not_connected。 */
export function setListenBrainzPlaylistsPublic(playlistsPublic: boolean, idempotencyKey: string): Promise<ApiResponse<ScrobblingStatusDTO>> {
  return apiRequest({ method: "PUT", path: `${member}/listenbrainz/settings`, body: { playlists_public: playlistsPublic }, idempotencyKey }, decodeScrobblingStatus);
}

/** 断开：删除凭据和未发的同步项，返回改后的状态。 */
export function disconnectScrobbling(service: ScrobbleService, idempotencyKey: string): Promise<ApiResponse<ScrobblingStatusDTO>> {
  return apiRequest({ method: "DELETE", path: `${member}/${service}`, idempotencyKey }, decodeScrobblingStatus);
}

export function fetchLastfmKey(signal?: AbortSignal): Promise<ApiResponse<LastfmKeyDTO>> {
  return apiRequest({ method: "GET", path: keyPath, signal }, decodeLastfmKey);
}

/** 设置或清除（null）自定义密钥；更换后已有的 Last.fm 连接需要重新连接。 */
export function saveLastfmKey(value: { apiKey: string; sharedSecret: string } | null, idempotencyKey: string): Promise<ApiResponse<LastfmKeyDTO>> {
  return value === null
    ? apiRequest({ method: "DELETE", path: keyPath, idempotencyKey }, decodeLastfmKey)
    : apiRequest({ method: "PUT", path: keyPath, body: { api_key: value.apiKey, shared_secret: value.sharedSecret }, idempotencyKey }, decodeLastfmKey);
}
