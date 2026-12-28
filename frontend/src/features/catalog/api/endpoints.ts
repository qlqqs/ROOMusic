import type { ApiResponse } from "../../../shared/api";
import { decodeSimilarTracks, decodeTrackSummaries, type TrackSummaryDTO } from "./track-summary";
import { decodeSongPage, decodeSongQueue, type SongPageDTO, type SongQueueDTO, type SongQueueOrder } from "./songs/decoders";
import type { SongSort } from "../song-search";
import { apiRequest } from "../../../shared/api";
import {
  decodeCatalogState,
  decodeCatalogStats,
  decodeReleaseComparison,
  decodeReleaseDetail,
  decodeRecentlyAdded,
  decodeLibraryTotals,
  decodeReleaseEvidence,
  decodeReleaseGroupAddedPage,
  decodeReleaseGroupDetail,
  decodeReleaseGroupPage,
  type CatalogStateDTO,
  type CatalogStatsDTO,
  type RecentlyAddedDTO,
  type LibraryTotalsDTO,
  type ReleaseComparisonDTO,
  type ReleaseDetailDTO,
  type ReleaseEvidenceDTO,
  type ReleaseGroupDetailDTO,
  type ReleaseGroupPageDTO,
} from "./decoders";

export type ReleaseGroupListParams = {
  page: number;
  pageSize: number;
  /** 只要需要关注的发行组（attention=required）。 */
  attentionRequired: boolean;
  /** 搜索词（标题、艺人、专辑艺人与曲目）；调用方已经去掉首尾空白并限制在 200 字节以内。 */
  search?: string | undefined;
  /** 排序：省略即按标题（后端默认）；added_at_desc 按加入时间倒序。 */
  sort?: "added_at_desc" | undefined;
  signal?: AbortSignal | undefined;
};

export function fetchReleaseGroupPage(params: ReleaseGroupListParams): Promise<ApiResponse<ReleaseGroupPageDTO>> {
  const query = new URLSearchParams({ page: String(params.page), page_size: String(params.pageSize) });
  if (params.attentionRequired) query.set("attention", "required");
  if (params.search !== undefined && params.search !== "") query.set("q", params.search);
  if (params.sort === undefined) {
    return apiRequest({ method: "GET", path: `/api/v1/release-groups?${query}`, signal: params.signal }, decodeReleaseGroupPage);
  }
  // 按加入时间排序时每项必须带 added_at：旧服务忽略 sort 按标题返回时会被拒绝，不冒充“最近新增”。
  query.set("sort", params.sort);
  return apiRequest({ method: "GET", path: `/api/v1/release-groups?${query}`, signal: params.signal }, decodeReleaseGroupAddedPage);
}

/** 概览用的专辑数与需要关注的专辑数（所有登录用户）；服务端短缓存，最多约 5 秒的延迟。 */
export function fetchLibraryTotals(signal?: AbortSignal): Promise<ApiResponse<LibraryTotalsDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/catalog/totals", signal }, decodeLibraryTotals);
}

/** 最近新增的专辑（所有登录用户）：按加入时间倒序，固定最多 8 张；接口不接受分页或数量参数。 */
export function fetchRecentlyAdded(signal?: AbortSignal): Promise<ApiResponse<RecentlyAddedDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/release-groups/recently-added", signal }, decodeRecentlyAdded);
}

/** 资料库统计（所有登录用户）：专辑、曲目、艺术家与作曲家的数量。 */
export function fetchCatalogStats(signal?: AbortSignal): Promise<ApiResponse<CatalogStatsDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/catalog/stats", signal }, decodeCatalogStats);
}

// 下面几个接口的 ID 由调用方先用 isUuid 校验，不是 UUID 的值不会发请求。

/** 一个专辑组：组摘要加成员版本的摘要（最多 100 个，release_count 是完整数量）。 */
export function fetchReleaseGroup(groupId: string, signal?: AbortSignal): Promise<ApiResponse<ReleaseGroupDetailDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/release-groups/${groupId}`, signal }, decodeReleaseGroupDetail);
}

/** 一张专辑各个版本的对比数据（所有登录用户可读）：发行字段的有效值、介质与曲目、总时长与音频格式汇总，成员顺序与组详情一致。 */
export function fetchReleaseComparison(groupId: string, signal?: AbortSignal): Promise<ApiResponse<ReleaseComparisonDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/release-groups/${groupId}/comparison`, signal }, decodeReleaseComparison);
}

/** 一个发行版本的详情：介质、曲目、署名与证据摘要。 */
export function fetchRelease(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<ReleaseDetailDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}`, signal }, decodeReleaseDetail);
}

/** 完整证据（仅管理员）：字段值、候选、原因码与分组证据。 */
export function fetchReleaseEvidence(releaseId: string, signal?: AbortSignal): Promise<ApiResponse<ReleaseEvidenceDTO>> {
  return apiRequest({ method: "GET", path: `/api/v1/releases/${releaseId}/evidence`, signal }, decodeReleaseEvidence);
}

/** 目录状态（所有登录用户可读）：搜索与艺人数据的代次和是否已准备好。 */
export function fetchCatalogStatus(signal?: AbortSignal): Promise<ApiResponse<CatalogStateDTO>> {
  return apiRequest({ method: "GET", path: "/api/v1/catalog/status", signal }, decodeCatalogState);
}

/** 一批曲目的安全摘要（所有登录用户可读）：调用方先去重，1–1,000 个。播放器刷新队列里的显示元数据用它。 */
export function fetchTrackSummaries(trackIds: readonly string[], signal?: AbortSignal): Promise<ApiResponse<{ items: TrackSummaryDTO[] }>> {
  return apiRequest({ method: "POST", path: "/api/v1/tracks/summaries", body: { track_ids: trackIds }, signal }, decodeTrackSummaries);
}

/** 相似曲目的起点：曲目、专辑（专辑组 ID）或艺人。 */
export type SimilarStart = { type: "track" | "album" | "artist"; id: string };

/**
 * 与起点声音相似的曲目（所有登录用户可读）。起点还没分析是 409 sonic_pending（服务端已把它排到前面先分析），
 * 相似功能不可用是 503 sonic_unavailable。
 */
export function fetchSimilarTracks(start: SimilarStart, count: number, signal?: AbortSignal): Promise<ApiResponse<{ tracks: TrackSummaryDTO[] }>> {
  const query = new URLSearchParams({ type: start.type, id: start.id, count: String(count) });
  return apiRequest({ method: "GET", path: `/api/v1/similar?${query.toString()}`, signal }, decodeSimilarTracks);
}

/**
 * 封面取图的档位（最长边像素），按 2 倍像素密度选：128 给不超过 64px 的小图、模糊背景与取色，512 给卡片、页头与详情页的封面，
 * 1024 给全屏播放器与系统媒体信息。只用这三档，同一张封面在各处共用浏览器与服务端的缓存。
 */
export type ArtworkSize = 128 | 512 | 1024;

/**
 * 封面图片的地址，取不大于 size 的缩略图。图片由浏览器直接请求（同源，带会话 Cookie），不经过 apiRequest：它不是 JSON。
 * 资源 ID 是内容哈希加扩展名，后端保证只含字母、数字、点、下划线与连字符。
 */
export function artworkPath(resourceId: string, size: ArtworkSize): string {
  return `/api/v1/artworks/${encodeURIComponent(resourceId)}?size=${size}`;
}

// 歌曲列表与它的播放全部 / 随机播放候选（解码见 songs/decoders.ts）。
type SongListFilter = {
  /** 筛选词；调用方已经去掉首尾空白并限制在 200 字节以内。 */
  q?: string | undefined;
  /** 省略即按标题（后端默认）。 */
  sort?: SongSort | undefined;
};

function filterQuery({ q, sort }: SongListFilter): URLSearchParams {
  const query = new URLSearchParams();
  if (q !== undefined && q !== "") query.set("q", q);
  if (sort !== undefined) query.set("sort", sort);
  return query;
}

export function fetchSongPage(params: SongListFilter & { page: number; pageSize: number; signal?: AbortSignal | undefined }): Promise<ApiResponse<SongPageDTO>> {
  const query = filterQuery(params);
  query.set("page", String(params.page));
  query.set("page_size", String(params.pageSize));
  return apiRequest({ method: "GET", path: `/api/v1/tracks?${query}`, signal: params.signal }, decodeSongPage);
}

export function fetchSongQueue(filter: SongListFilter, order: SongQueueOrder, signal?: AbortSignal): Promise<ApiResponse<SongQueueDTO>> {
  const query = filterQuery(filter);
  query.set("order", order.kind);
  if (order.kind === "random") query.set("seed", order.seed);
  return apiRequest({ method: "GET", path: `/api/v1/tracks/queue?${query}`, signal }, decodeSongQueue);
}
