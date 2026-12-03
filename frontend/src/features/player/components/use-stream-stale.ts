import { useDelayedFlag } from "../../../shared/lib/use-delayed-flag";
import { usePlayerSelector } from "../player-provider";

/** 事件流断开超过这么久才标出来：重连通常一两秒就好。 */
const STALE_AFTER_MS = 2_000;

/** 播放区事件流断开超过两秒：播放状态可能不是最新的。 */
export function useStreamStale(): boolean {
  const disconnected = usePlayerSelector((snapshot) => !snapshot.streamConnected);
  return useDelayedFlag(disconnected, STALE_AFTER_MS);
}

/** 正在控制别的设备且事件流断开：进度是推算的，可能已经不对。本机出声时进度以本机为准。 */
export function useRemoteProgressStale(): boolean {
  const stale = useStreamStale();
  const remote = usePlayerSelector((snapshot) => !snapshot.isLocal && snapshot.zone !== null);
  return stale && remote;
}
