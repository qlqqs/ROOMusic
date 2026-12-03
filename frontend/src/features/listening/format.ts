import { albumArtistOf } from "../catalog";
import type { HistoryItemDTO } from "./api/decoders";

/** 计次规则：历史页“歌曲 N”旁的小字与空状态的说明，用户才知道为什么刚听过的曲目还没出现。 */
export const PLAY_COUNT_RULE = "曲目播放达到一半或 4 分钟（以较短者为准）后会记录在此处。";

/** 概览“最近播放”的空态：一句话写明没有记录与计次规则。 */
export const PLAY_COUNT_RULE_TEXT = `还没有播放记录。${PLAY_COUNT_RULE}`;

/** 历史里曲目的显示标题：标题为空白时写“（无标题）”，与放进队列时的规则相同。 */
export function historyTitleOf(item: Pick<HistoryItemDTO, "title">): string {
  return item.title.trim() === "" ? "（无标题）" : item.title;
}

/** 历史里曲目的显示艺人：曲目艺人为空白时退回到专辑艺人（没有专辑艺人时用发行艺人），与放进队列时的规则相同。 */
export function historyArtistOf(item: Pick<HistoryItemDTO, "artist" | "release">): string {
  return item.artist.trim() === "" ? albumArtistOf(item.release) : item.artist;
}
