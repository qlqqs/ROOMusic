import type { TrackSummaryDTO } from "../features/catalog/api/track-summary";
import type { DailyMixDTO } from "../features/personal/api/decoders";
import { personalTrack } from "./personal-data";

export const dailyMixDate = "2026-12-09";
export const dailyMixPlaylistId = "00000000-0000-4000-8000-000000000015";

export function dailyMixTracks(first: number, count: number): TrackSummaryDTO[] {
  return Array.from({ length: count }, (_, index) => {
    const number = first + index;
    return personalTrack(number, {
      title: `推荐曲目 ${number}`,
      artist: `推荐艺人 ${number}`,
      duration_seconds: 120,
      present: true,
      source: { source_kind: "flac_vorbis_comment", codec: "flac", bit_depth: 16, sample_rate: 44100, channels: 2, bitrate: null },
    });
  });
}

export function dailyMixOf(tracks: readonly TrackSummaryDTO[], generation = 0): DailyMixDTO {
  return {
    date: dailyMixDate,
    generation,
    playlist_id: dailyMixPlaylistId,
    track_count: tracks.length,
    duration_seconds: tracks.reduce((seconds, track) => seconds + (track.duration_seconds ?? 0), 0),
    fresh_track_ids: tracks.filter((_, index) => index % 2 === 0).map((track) => track.track_id),
    preview: tracks.slice(0, 10),
  };
}
