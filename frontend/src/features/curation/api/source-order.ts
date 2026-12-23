import type { ApiResponse } from "../../../shared/api";
import { apiRequest, decode as d } from "../../../shared/api";

// 外部来源先后（管理员，ADR 0012 D6；合同见 .trellis/spec/backend/curation-artist-contracts.md 第 6.3 节）。
// 每种能力一列，按先后依次询问；识别里 MusicBrainz 与插件一样可调，只决定外部值显示的先后。插件名是插件作者写的不可信文本，只按纯文本显示。

export const SOURCE_ORDER_CAPABILITIES = ["identification", "cover_art", "lyrics", "artist_image", "artist_bio", "album_description"] as const;
export type SourceOrderCapability = (typeof SOURCE_ORDER_CAPABILITIES)[number];

const sourceOrderDecoder = d.object({
  capability: d.oneOf(SOURCE_ORDER_CAPABILITIES),
  version: d.integer({ min: 0 }),
  sources: d.array(d.object({ id: d.string({ min: 1, max: 80 }), name: d.string({ max: 200 }) }), { max: d.unbounded }),
});
export type SourceOrderDTO = d.Infer<typeof sourceOrderDecoder>;

const decodeSourceOrder = d.defineDecoder(sourceOrderDecoder);
const decodeSourceOrders = d.defineDecoder(d.object({ items: d.array(sourceOrderDecoder, { max: SOURCE_ORDER_CAPABILITIES.length }) }));

const BASE = "/api/v1/admin/curation/source-order" as const;

export function fetchSourceOrders(signal?: AbortSignal): Promise<ApiResponse<{ items: SourceOrderDTO[] }>> {
  return apiRequest({ method: "GET", path: BASE, signal }, decodeSourceOrders);
}

/** 提交一种能力的完整先后；version 是读到的版本，别人先改过时返回 409 order_conflict。 */
export function setSourceOrder(capability: SourceOrderCapability, version: number, sources: readonly string[]): Promise<ApiResponse<SourceOrderDTO>> {
  return apiRequest({ method: "PUT", path: `${BASE}/${capability}` as const, body: { version, sources } }, decodeSourceOrder);
}
