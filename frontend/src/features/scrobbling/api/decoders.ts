import { decode as d } from "../../../shared/api";

// 听歌同步（Last.fm、ListenBrainz）的接口类型与解码器。凭据只在请求里出现，响应只有状态和末四位。

export const scrobbleAccountStates = ["disconnected", "active", "reauth_required"] as const;
export const lastfmKeySources = ["bundled", "custom", "missing"] as const;

/**
 * 一个服务的连接状态：state 为 disconnected 时其余字段都是空值，各待发数为 0。
 * last_error 是错误代码（invalid_credential、app_key_changed、upstream_unavailable），只在需要提示时使用。
 * 待发数：pending 是新播放（14 天内），pending_history 是连接前补发的播放，pending_loves 是红心，pending_playlists 是歌单。
 * available 只有 Last.fm 有：实例有没有可用的应用密钥。playlists_public 只有 ListenBrainz 有：同步过去的歌单是否公开。
 */
const accountDecoder = d.object({
  connected: d.boolean(),
  state: d.oneOf(scrobbleAccountStates),
  remote_username: d.nullable(d.string({ min: 1, max: 256 })),
  base_url: d.nullable(d.string({ min: 1, max: 2048 })),
  last_sent_at: d.nullable(d.timestamp()),
  last_error: d.nullable(d.string({ min: 1, max: 64 })),
  pending: d.integer({ min: 0 }),
  pending_history: d.integer({ min: 0 }),
  pending_loves: d.integer({ min: 0 }),
  pending_playlists: d.integer({ min: 0 }),
  available: d.optional(d.boolean()),
  playlists_public: d.optional(d.boolean()),
});
export type ScrobbleAccountDTO = d.Infer<typeof accountDecoder>;

const statusDecoder = d.object({ lastfm: accountDecoder, listenbrainz: accountDecoder });
export type ScrobblingStatusDTO = d.Infer<typeof statusDecoder>;
export const decodeScrobblingStatus = d.defineDecoder(statusDecoder);

const authorizeDecoder = d.object({ url: d.string({ min: 1, max: 4096, pattern: /^https?:\/\// }) });
export const decodeLastfmAuthorize = d.defineDecoder(authorizeDecoder);

/** Last.fm 应用密钥（管理员）：source 是生效的来源；missing 时末四位为空串。 */
const keyDecoder = d.object({
  source: d.oneOf(lastfmKeySources),
  api_key_last_four: d.string({ max: 4 }),
  shared_secret_last_four: d.string({ max: 4 }),
});
export type LastfmKeyDTO = d.Infer<typeof keyDecoder>;
export const decodeLastfmKey = d.defineDecoder(keyDecoder);
