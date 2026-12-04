import { formatSpokenDuration } from "../../shared/lib/duration";
import { PERSONAL_TRACK_LIMIT } from "./api/decoders";
import { messagesFor } from "../../shared/i18n";
import { personalMessages } from "./messages";

// 歌单写操作的失败文案（按错误码选，不比较后端 message）与回执的提示。

export function playlistFailureMessages() {
  const m = messagesFor(personalMessages);
  return {
    revision_conflict: m.revisionConflict,
    playlist_limit_reached: m.playlistLimit,
    playlist_track_limit_reached: m.trackLimit(PERSONAL_TRACK_LIMIT),
    idempotency_conflict: m.idempotencyConflict,
    not_found: m.playlistGone,
  } as const;
}

/** 加入的结果：一首时说加入了哪个歌单；一批时说“已加入 N 首，M 首已在歌单里”。一首都没加时说已经在里面。 */
export function addedText(name: string, counts: { added_count: number; existing_count: number }, single: boolean): string {
  const m = messagesFor(personalMessages);
  if (counts.added_count === 0) return single || counts.existing_count === 1 ? m.alreadyInNamed(name) : m.allAlreadyIn(name);
  if (single) return m.addedTo(name);
  return m.addedCount(name, counts.added_count, counts.existing_count);
}

/** 超出上限时新增入口的说明（撤销可以让歌单暂时超过上限）。 */
export function overLimitText(overLimitCount: number): string {
  return messagesFor(personalMessages).overLimit(overLimitCount);
}

type PlaylistLength = { track_count: number; duration_seconds: number; unknown_duration_count: number };

/**
 * 歌单的总时长，如“1 小时 20 分钟”。有时长未知的曲目时，已知的时长只是下限，写成“1 小时 20 分钟以上”；
 * 空歌单、全都不知道时长（或已知的加起来是 0）时是空串。
 */
export function playlistDurationText(playlist: PlaylistLength): string {
  if (playlist.track_count === 0) return "";
  if (playlist.unknown_duration_count === 0) return formatSpokenDuration(playlist.duration_seconds);
  if (playlist.unknown_duration_count >= playlist.track_count || playlist.duration_seconds <= 0) return "";
  return messagesFor(personalMessages).atLeast(formatSpokenDuration(playlist.duration_seconds, { floor: true }));
}

/** 歌单卡片上的曲目数与总时长，如“12 首 · 1 小时 20 分钟”；没有总时长时只写曲目数。 */
export function playlistMetaText(playlist: PlaylistLength): string {
  const count = messagesFor(personalMessages).trackCount(playlist.track_count);
  const duration = playlistDurationText(playlist);
  return duration === "" ? count : `${count} · ${duration}`;
}
