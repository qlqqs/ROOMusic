import { viewerQueryKey } from "../auth";
import type { FavoriteKind } from "./api/decoders";

type ListParams = { page: number; pageSize: number; revision: number | null };

/** 批量状态的键：ID 小写、去重并排序，同一批 ID 不管传入顺序都命中同一个缓存条目。 */
export function lookupIdsKey(ids: { trackIds: readonly string[]; groupIds: readonly string[] }): { trackIds: string[]; groupIds: string[] } {
  const normalize = (values: readonly string[]) => [...new Set(values.map((value) => value.toLowerCase()))].sort();
  return { trackIds: normalize(ids.trackIds), groupIds: normalize(ids.groupIds) };
}

// 全部以 ["viewer", 代次, "personal", …] 开头：换用户或重新登录后旧缓存不会被命中。revision 没有时写 null。
export const personalKeys = {
  /** 本人的全部收藏、评分与歌单查询：窗口重新聚焦、其他标签页通知变化时一起重新读取。 */
  all: (generation: number) => viewerQueryKey(generation, "personal"),
  /** 收藏的全部查询（两栏、批量状态、“播放全部”候选）：任何一个心形切换之后失效。 */
  favorites: (generation: number) => viewerQueryKey(generation, "personal", "favorites"),
  favoriteList: (generation: number, kind: FavoriteKind, params: ListParams) => viewerQueryKey(generation, "personal", "favorites", kind, "list", params),
  /** 全部批量心形状态（前缀）：心形切换成功后按目标修补每一份。 */
  favoriteLookups: (generation: number) => viewerQueryKey(generation, "personal", "favorites", "lookup"),
  favoriteLookup: (generation: number, ids: { trackIds: readonly string[]; groupIds: readonly string[] }) =>
    viewerQueryKey(generation, "personal", "favorites", "lookup", lookupIdsKey(ids)),
  /** 一批艺人的收藏状态（与曲目、专辑的批量状态分开请求，同在 lookup 前缀下，一起修补与失效）。 */
  favoriteArtistLookup: (generation: number, artistIds: readonly string[]) =>
    viewerQueryKey(generation, "personal", "favorites", "lookup", { artistIds: [...new Set(artistIds.map((id) => id.toLowerCase()))].sort() }),
  favoriteQueue: (generation: number) => viewerQueryKey(generation, "personal", "favorites", "track", "queue"),
  /** 心形切换的写操作（前缀）：批量状态据此叠加进行中的切换。 */
  favoriteToggles: (generation: number) => viewerQueryKey(generation, "personal", "favorite-toggle"),
  favoriteToggle: (generation: number, kind: FavoriteKind, id: string) => viewerQueryKey(generation, "personal", "favorite-toggle", kind, id.toLowerCase()),
  /** 评分的全部查询（批量状态）：任何一处评分写入之后失效。 */
  ratings: (generation: number) => viewerQueryKey(generation, "personal", "ratings"),
  /** 全部批量评分状态（前缀）：写入成功后按目标修补每一份。 */
  ratingLookups: (generation: number) => viewerQueryKey(generation, "personal", "ratings", "lookup"),
  ratingLookup: (generation: number, ids: { trackIds: readonly string[]; groupIds: readonly string[] }) =>
    viewerQueryKey(generation, "personal", "ratings", "lookup", lookupIdsKey(ids)),
  ratingArtistLookup: (generation: number, artistIds: readonly string[]) =>
    viewerQueryKey(generation, "personal", "ratings", "lookup", { artistIds: [...new Set(artistIds.map((id) => id.toLowerCase()))].sort() }),
  /** “我的评分”的一页：评分写入后随评分的全部查询失效，按新值重新读取。 */
  ratedList: (generation: number, kind: FavoriteKind, params: { minRating: number; sort: string; page: number; pageSize: number }) =>
    viewerQueryKey(generation, "personal", "ratings", "list", kind, params),
  ratingQueue: (generation: number, filter: { minRating: number; sort: string }) => viewerQueryKey(generation, "personal", "ratings", "queue", filter),
  /** 评分的写操作（前缀）：批量状态据此叠加进行中的写入。 */
  ratingWrites: (generation: number) => viewerQueryKey(generation, "personal", "rating-write"),
  ratingWrite: (generation: number, kind: FavoriteKind, id: string) => viewerQueryKey(generation, "personal", "rating-write", kind, id.toLowerCase()),
  /** 歌单的全部查询：列表、各歌单的详情、条目、候选与“在哪些歌单里”。 */
  playlists: (generation: number) => viewerQueryKey(generation, "personal", "playlists"),
  playlistList: (generation: number, params: { page: number; pageSize: number }) => viewerQueryKey(generation, "personal", "playlists", "list", params),
  /** “添加到歌单…”对话框里逐页加载的歌单（与列表页的分页缓存分开）。 */
  playlistPicker: (generation: number) => viewerQueryKey(generation, "personal", "playlists", "list", "picker"),
  /** 一个歌单的全部查询（前缀）。 */
  playlist: (generation: number, playlistId: string) => viewerQueryKey(generation, "personal", "playlists", "id", playlistId),
  playlistDetail: (generation: number, playlistId: string) => viewerQueryKey(generation, "personal", "playlists", "id", playlistId, "detail"),
  /** 一个歌单的全部条目页（前缀）。 */
  playlistItemPages: (generation: number, playlistId: string) => viewerQueryKey(generation, "personal", "playlists", "id", playlistId, "items"),
  playlistItems: (generation: number, playlistId: string, params: ListParams) => viewerQueryKey(generation, "personal", "playlists", "id", playlistId, "items", params),
  playlistQueue: (generation: number, playlistId: string) => viewerQueryKey(generation, "personal", "playlists", "id", playlistId, "queue"),
  /** 当天的每日推荐（概览卡片、歌单页的日期签与“换一批”）。 */
  dailyMix: (generation: number) => viewerQueryKey(generation, "personal", "daily-mix"),
  containingTrack: (generation: number, trackId: string) => viewerQueryKey(generation, "personal", "playlists", "containing-track", trackId.toLowerCase()),
};
