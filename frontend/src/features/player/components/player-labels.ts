import { dsdRateName } from "../../../shared/lib/dsd";
import type { PlayMode, PlayerTrack } from "../engine/queue";
import type { CommandRejection, GroupMemberState, PlaybackFailureReason, PlayerStatus } from "../zones/model";
import { messagesFor } from "../../../shared/i18n";
import { playerMessages } from "../messages";

/** 播放模式按钮的读屏名与悬停提示：写出当前模式。 */
export const playModeLabels: Record<PlayMode, string> = { get sequential() { return messagesFor(playerMessages).playModeSequential; }, get repeat_all() { return messagesFor(playerMessages).playModeRepeatAll; }, get repeat_one() { return messagesFor(playerMessages).playModeRepeatOne; }, get shuffle() { return messagesFor(playerMessages).playModeShuffle; } };
export const statusLabels: Record<PlayerStatus, string> = { get idle() { return messagesFor(playerMessages).statusIdle; }, get loading() { return messagesFor(playerMessages).statusLoading; }, get playing() { return messagesFor(playerMessages).statusPlaying; }, get paused() { return messagesFor(playerMessages).statusPaused; }, get buffering() { return messagesFor(playerMessages).statusBuffering; } };
export const failureLabels: Record<PlaybackFailureReason, string> = { get not_found() { return messagesFor(playerMessages).failureNotFound; }, get root_disabled() { return messagesFor(playerMessages).failureRootDisabled; }, get unsupported_format() { return messagesFor(playerMessages).failureUnsupportedFormat; }, get source_unavailable() { return messagesFor(playerMessages).failureSourceUnavailable; }, get source_changed() { return messagesFor(playerMessages).failureSourceChanged; }, get decode_failed() { return messagesFor(playerMessages).failureDecodeFailed; } };
/** 被拒的命令里用户能自己处理的原因（设备列表的失败提示也用它）。 */
export const rejectionLabels: Record<CommandRejection["reason"], string> = { get zone_offline() { return messagesFor(playerMessages).rejectionZoneOffline; }, get device_grouped() { return messagesFor(playerMessages).rejectionDeviceGrouped; } };
/** 组内成员的状态（组面板的状态图标的读屏名与提示）。 */
export const groupMemberStateLabels: Record<GroupMemberState, string> = { get active() { return messagesFor(playerMessages).memberActive; }, get joining() { return messagesFor(playerMessages).memberJoining; }, get waiting() { return messagesFor(playerMessages).memberWaiting; }, get dropped() { return messagesFor(playerMessages).memberDropped; }, get offline() { return messagesFor(playerMessages).memberOffline; }, get busy() { return messagesFor(playerMessages).memberBusy; } };
/** 局域网设备种类与编组协议的显示名（产品名，不翻译）；其他局域网设备显示“局域网”。 */
const lanKindNames: Readonly<Record<string, string>> = { cast: "Google Cast", airplay: "AirPlay", slimproto: "SlimProto", sonos: "Sonos" };
export function lanKindLabel(kind: string): string {
  return lanKindNames[kind] ?? messagesFor(playerMessages).lan;
}
export function sourceFormat(track: PlayerTrack): string {
  const m = messagesFor(playerMessages);
  const source = track.source;
  const dsd = source.sampleRate === null ? null : dsdRateName(source.sampleRate);
  if (dsd !== null) return `${source.codec?.toUpperCase() ?? "DSD"} ${dsd}`;
  return `${source.codec?.toUpperCase() ?? m.unknownCodec}${source.bitDepth === null ? "" : ` ${source.bitDepth}`}${source.sampleRate === null ? "" : `/${source.sampleRate / 1000}`}`;
}

/** 增益：一位小数，负号用 −，正值带 +，0 写 0.0 dB。 */
export function gainLabel(db: number): string {
  const rounded = Math.round(db * 10) / 10;
  if (rounded === 0) return "0.0 dB";
  return `${rounded < 0 ? "−" : "+"}${Math.abs(rounded).toFixed(1)} dB`;
}
