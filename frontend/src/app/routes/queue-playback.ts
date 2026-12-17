import type { TrackSummaryDTO } from "../../features/catalog";
import type { CapabilityTable } from "../../features/player";
import { messagesFor } from "../../shared/i18n";
import { routeMessages } from "./messages";
import { playerTrackOfSummary, unplayableReason } from "./track-playback";

// 艺人与歌曲的“播放全部 / 随机播放”共用的规则：候选都来自服务端（已去掉文件缺失的，最多 10,000 首），
// 这里去掉这个浏览器放不了的，并把结果写成一句话。

/** 候选里这个浏览器能放的曲目，以及放不了的数目。 */
export function playableCandidates(items: readonly TrackSummaryDTO[], table: CapabilityTable) {
  const tracks = items.map(playerTrackOfSummary).filter((track) => unplayableReason(track, true, table) === null);
  return { tracks, unsupported: items.length - tracks.length };
}

/**
 * 放进队列的提示：放了几首；跳过了几首（文件缺失的与这个浏览器放不了的分开说）；truncated 是候选超过上限时的一句说明（没有超过时为空）。
 */
export function queueNotice(queued: number, { missing, unsupported, truncated }: { missing: number; unsupported: number; truncated: string }): string {
  const m = messagesFor(routeMessages);
  const skipped = [missing > 0 ? m.missingFiles(missing) : "", unsupported > 0 ? m.unsupportedHere(unsupported) : ""].filter((part) => part !== "");
  const head = queued === 0 ? m.nothingPlayable : m.selectedTracks(queued);
  const skippedText = skipped.length === 0 ? "" : m.skippedList(skipped);
  return [head, skippedText, truncated].filter((part) => part !== "").join(m.sentenceJoin);
}
