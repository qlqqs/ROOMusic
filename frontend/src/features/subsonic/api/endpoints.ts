import type { ApiResponse } from "../../../shared/api";
import { apiRequest } from "../../../shared/api";
import {
  decodeCreatedSubsonicApiKey,
  decodeSubsonicApiKeys,
  decodeSubsonicApiKeySecret,
  decodeSubsonicConnection,
  decodeSubsonicSettings,
  type CreatedSubsonicApiKeyDTO,
  type SubsonicApiKeyListDTO,
  type SubsonicConnectionDTO,
  type SubsonicSettingsDTO,
} from "./decoders";

export function fetchSubsonicConnection(signal?: AbortSignal): Promise<ApiResponse<SubsonicConnectionDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/me/subsonic", signal }, decodeSubsonicConnection);
}

/** 选点唱机控制的播放区；null 改回“最近播放过的播放区”。返回改后的连接状态；不是本人的播放区 404 not_found。 */
export function setJukeboxZone(zoneId: string | null): Promise<ApiResponse<SubsonicConnectionDTO>> {
  return apiRequest({ method: "PUT", path: "/api/v1/me/subsonic", body: { jukebox_zone_id: zoneId } }, decodeSubsonicConnection);
}

/** 确认一次登录密码，服务器加密保存副本；密码不对 403 current_password_incorrect，输错太多 429，实例已关闭 409 subsonic_disabled。 */
export function confirmSubsonicPassword(password: string): Promise<ApiResponse<null>> {
  return apiRequest({ method: "POST", path: "/api/v1/me/subsonic/confirm-password", body: { password } }, () => null);
}

export function fetchSubsonicSettings(signal?: AbortSignal): Promise<ApiResponse<SubsonicSettingsDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/admin/subsonic", signal }, decodeSubsonicSettings);
}

/** 开关实例的 Subsonic 接口；关闭时服务器同时删除全部登录密码副本。返回改后的状态。 */
export function setSubsonicEnabled(enabled: boolean): Promise<ApiResponse<SubsonicSettingsDTO>> {
  return apiRequest({ method: "PUT", path: "/api/v1/admin/subsonic", body: { enabled } }, decodeSubsonicSettings);
}

const apiKeysPath = "/api/v1/me/subsonic/api-keys";

/** 本人的 API 密钥，新建的在前；不含明文。 */
export function fetchSubsonicApiKeys(signal?: AbortSignal): Promise<ApiResponse<SubsonicApiKeyListDTO>> {
  return apiRequest({ method: "GET", path: apiKeysPath, signal }, decodeSubsonicApiKeys);
}

/** 生成一把密钥，返回元数据加明文；名称不是 1 到 64 个字时 400 invalid_input。 */
export function createSubsonicApiKey(name: string): Promise<ApiResponse<CreatedSubsonicApiKeyDTO>> {
  return apiRequest({ method: "POST", path: apiKeysPath, body: { name } }, decodeCreatedSubsonicApiKey);
}

/** 取回明文，随时可以再取；已吊销或不是本人的 404 not_found。 */
export function revealSubsonicApiKey(id: string): Promise<ApiResponse<{ secret: string }>> {
  return apiRequest({ method: "GET", path: `${apiKeysPath}/${encodeURIComponent(id)}/secret` }, decodeSubsonicApiKeySecret);
}

/** 吊销：用它的客户端马上不能登录；已吊销的 404 not_found。 */
export function revokeSubsonicApiKey(id: string): Promise<ApiResponse<null>> {
  return apiRequest({ method: "DELETE", path: `${apiKeysPath}/${encodeURIComponent(id)}` }, () => null);
}
