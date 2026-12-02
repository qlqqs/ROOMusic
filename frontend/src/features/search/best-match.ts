import type { SearchAlbumItemDTO, SearchArtistItemDTO, SearchTrackItemDTO } from "./api/decoders";

export type BestMatch =
  | { kind: "artist"; item: SearchArtistItemDTO }
  | { kind: "album"; item: SearchAlbumItemDTO }
  | { kind: "track"; item: SearchTrackItemDTO };

/**
 * “全部”总览里的最佳匹配：只在名字与查询词完全相同时给出（2026-12 用户决定），依次看艺人（名字或别名）、专辑名、曲目名；
 * 都没有时是 null，页面不显示这一块。后端按匹配档次排序，完全相同的一定排在每类第一条，所以只看第一条。
 * 后端只分完全相同、开头相同、包含三档，没有“整词相同”，开头相同的不当作最佳匹配（“bach”不应选中“Bachelor Kings”）。
 */
export function bestMatchOf(
  artists: readonly SearchArtistItemDTO[] | undefined,
  albums: readonly SearchAlbumItemDTO[] | undefined,
  tracks: readonly SearchTrackItemDTO[] | undefined,
): BestMatch | null {
  const artist = artists?.[0];
  if (artist !== undefined && artist.match.kind === "exact" && (artist.match.field === "artist_name" || artist.match.field === "artist_alias")) return { kind: "artist", item: artist };
  const album = albums?.[0];
  if (album !== undefined && album.match.kind === "exact" && album.match.field === "release_title") return { kind: "album", item: album };
  const track = tracks?.[0];
  if (track !== undefined && track.match.kind === "exact" && track.match.field === "track_title") return { kind: "track", item: track };
  return null;
}
