import { decodeSongPage, type SongPageDTO } from "../features/catalog/api/songs/decoders";
import { sampleBody } from "./api-samples";

/** 两个发行的同一首歌，合并到歌曲页默认大小的首页。 */
export function songVersionsPage(): SongPageDTO {
  const first = decodeSongPage(sampleBody("tracks/list"));
  const second = decodeSongPage(sampleBody("tracks/list-page-2"));
  return { items: [...first.items, ...second.items], pagination: { ...second.pagination, page: 1, page_size: 50 } };
}
