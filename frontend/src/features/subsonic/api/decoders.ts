import { decode as d } from "../../../shared/api";

// Subsonic 兼容接口的网页端设置（合同见 .trellis/spec/backend/subsonic-contracts.md）。纯类型与解码器。

/**
 * 本人的连接状态：ready 表示服务器存有能解密的登录密码副本，令牌方式可用。
 * jukebox_zone_id 是点唱机控制的播放区；没选过、或选的播放区已不存在时为 null，服务器按最近播放过的播放区处理。
 */
const connectionDecoder = d.object({
  enabled: d.boolean(),
  ready: d.boolean(),
  username: d.string({ min: 1, max: 256 }),
  jukebox_zone_id: d.nullable(d.uuid()),
});
export type SubsonicConnectionDTO = d.Infer<typeof connectionDecoder>;
export const decodeSubsonicConnection = d.defineDecoder(connectionDecoder);

/** 实例开关（管理员）。 */
const settingsDecoder = d.object({ enabled: d.boolean() });
export type SubsonicSettingsDTO = d.Infer<typeof settingsDecoder>;
export const decodeSubsonicSettings = d.defineDecoder(settingsDecoder);

/** 一把 API 密钥的元数据；列表里没有明文。last_used_at 在服务器上至多每分钟更新一次。 */
const apiKeyShape = {
  id: d.uuid(),
  name: d.string({ min: 1, max: 64 }),
  created_at: d.timestamp(),
  last_used_at: d.nullable(d.timestamp()),
};
const apiKeyDecoder = d.object(apiKeyShape);
export type SubsonicApiKeyDTO = d.Infer<typeof apiKeyDecoder>;
export const decodeSubsonicApiKeys = d.defineDecoder(d.object({ items: d.array(apiKeyDecoder, { max: d.unbounded }) }));
export type SubsonicApiKeyListDTO = ReturnType<typeof decodeSubsonicApiKeys>;

/** 生成结果：元数据加明文。 */
export const decodeCreatedSubsonicApiKey = d.defineDecoder(d.object({ ...apiKeyShape, secret: d.string({ min: 1 }) }));
export type CreatedSubsonicApiKeyDTO = ReturnType<typeof decodeCreatedSubsonicApiKey>;

/** 取回明文：只有本人能取回自己的密钥。 */
export const decodeSubsonicApiKeySecret = d.defineDecoder(d.object({ secret: d.string({ min: 1 }) }));
