import type { ReleaseGroupSummaryDTO } from "../features/catalog/api/decoders";
import type { ConflictPageDTO, CorrectionPageDTO, MatchCandidateDTO, RelaxedMatchDTO } from "../features/curation/api/decoders";
import { albumGroup, releaseDetailOf, type CatalogData } from "./catalog-data";
import { enableCuration, type CurationData } from "./curation-data";

const id = (index: number) => `00000000-0000-4000-8000-00000000${String(index).padStart(4, "0")}`;

export const conflictAlbumTitle = "潮线以北";
export const conflictDirectory = "纸屿/潮线以北/单碟首版";
export const candidateGood = "选择此候选：潮线以北 纸屿 2000 JP 10 首";
export const candidateMismatch = "选择此候选：潮线以北 纸屿 2002 GB 12 首";

function conflictOf(group: ReleaseGroupSummaryDTO, index: number, candidates: MatchCandidateDTO[]): ConflictPageDTO["items"][number] {
  const release = group.representative;
  return {
    release_id: release.id,
    group_id: group.id,
    directory: index === 1 ? conflictDirectory : `纸屿/${release.title}`,
    title: release.title,
    artist: release.artist,
    artwork: release.artwork,
    source: "musicbrainz",
    status: "conflict",
    checked_at: "2026-01-05T08:00:00Z",
    reason: index === 1 ? "track_count" : "duration_mismatch",
    conflicts: [index === 1 ? "track_count" : "duration_mismatch"],
    categories: [index === 1 ? "structure" : "duration"],
    candidates,
    snapshot_id: id(50 + index),
    selection: null,
    accepted_differences: [],
    found_via_hint: false,
  };
}

function candidate(index: number, title: string, trackCount: number, country: string, artist = "纸屿"): MatchCandidateDTO {
  return {
    entity: "release",
    external_id: id(100 + index),
    release_group_id: id(200),
    title,
    artist,
    date: String(2000 + index),
    country,
    track_count: trackCount,
    barcode: "",
    catalog_numbers: [`RM-${2000 + index}`],
    method: "search",
    source: "musicbrainz",
    status: "",
  };
}

export function seedMatches(curation: CurationData, catalog: CatalogData) {
  const local = albumGroup(201, { title: conflictAlbumTitle, artist: "纸屿", artwork: true, track_count: 10, year: 1998 });
  const second = albumGroup(202, { title: "离岸列车", artist: "纸屿" });
  const relaxed = albumGroup(203, { title: "远处的灯", artist: "合成乐团", artwork: true });
  const corrected = albumGroup(204, { title: "潮间带", artist: "合成歌手", artwork: true });
  const inactive = albumGroup(205, { title: "退潮以后", artist: "合成歌手" });
  catalog.groups = [local, second, relaxed, corrected, inactive];
  catalog.releases.set(local.representative.id, releaseDetailOf(local.representative, { media_type: "CD", edition: "单碟首版" }));

  const matching = candidate(0, conflictAlbumTitle, 10, "JP");
  const mismatch = candidate(2, conflictAlbumTitle, 12, "GB");
  const other = candidate(1, "潮线以南", 8, "JP");
  const otherEdition = candidate(3, "潮线以南", 9, "GB");
  const sameTitleOtherArtist = candidate(4, conflictAlbumTitle, 7, "JP", "盐风");
  const first = conflictOf(local, 1, [other, otherEdition, matching, mismatch, sameTitleOtherArtist]);
  const next = conflictOf(second, 2, [candidate(5, "离岸列车", 10, "JP")]);
  curation.conflicts = [first, next];
  enableCuration(curation);
  curation.releases = { ...curation.releases, total: 7, processed: 7, conflict: 7 };

  const relaxedItem = (group: ReleaseGroupSummaryDTO, uncertain: boolean): RelaxedMatchDTO => ({
    source: "musicbrainz", method: "search", relaxed: true, object_type: uncertain ? "release_group_match" : "release",
    operation_id: id(uncertain ? 601 : 602), external_id: id(uncertain ? 701 : 702),
    local: { fields: { title: group.representative.title }, tracks: [] },
    external: null, external_edition: null, basis: null, verification: null, rule: null,
    release_id: group.representative.id,
    group_id: group.id,
    title: group.representative.title,
    artist: group.representative.artist,
    artwork: group.representative.artwork,
    level: uncertain ? "release_group" : "release",
    version_uncertain: uncertain,
    accepted_differences: uncertain ? [] : ["barcode_mismatch"],
    checked_at: "2026-01-05T08:00:00Z",
  });
  curation.relaxed = [relaxedItem(relaxed, true), relaxedItem(second, false)];

  const correctionItem = (group: ReleaseGroupSummaryDTO, active: boolean): CorrectionPageDTO["items"][number] => ({
    release_id: group.representative.id,
    group_id: group.id,
    title: group.representative.title,
    artist: group.representative.artist,
    artwork: group.representative.artwork,
    fields: [{
      track_id: null, track_title: null, model: "mock-model", review_basis: null,
      field: "album_artist",
      before: "合成歌手 (Synth Singer)",
      after: "合成歌手",
      directory_key: "synth-singer",
      operation_id: id(300),
      active,
      inactive_reason: active ? null : "local_changed",
      sources: [{ file_id: "singer-file", path: "合成歌手/潮间带/01.flac", quote: "合成歌手 (Synth Singer)", tag: "ALBUMARTIST" }],
    }],
  });
  curation.corrections.items = [correctionItem(corrected, true), correctionItem(inactive, false)];
  curation.corrections.progress = { ...curation.corrections.progress, corrected_releases: 1, written_fields: 1 };

  return { first, next, matching, mismatch, relaxed, corrected };
}
