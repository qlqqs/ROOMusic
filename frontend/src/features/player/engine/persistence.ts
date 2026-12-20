// 旧版本（浏览器本地播放）留在 localStorage 的音量与静音：设备偏好，只在登记设备时读作初值，不删除（合同 §8）。
import { decode as d } from "../../../shared/api";

export type StorageLike = Pick<Storage, "getItem" | "setItem" | "removeItem">;

export const VOLUME_STORAGE_KEY = "roomusic:player-volume:v1";

export type VolumeSetting = { volume: number; muted: boolean };
export const defaultVolume: VolumeSetting = { volume: 1, muted: false };

const volumeDecoder = d.defineDecoder(
  d.object({ version: d.literal(1), volume: d.number({ min: 0, max: 1 }), muted: d.boolean() }),
);

/** 读取音量偏好；没有、损坏或存储不可用时用默认值。 */
export function loadVolume(storage: StorageLike | null): VolumeSetting {
  if (storage === null) return defaultVolume;
  try {
    const text = storage.getItem(VOLUME_STORAGE_KEY);
    if (text === null) return defaultVolume;
    const saved = volumeDecoder(JSON.parse(text));
    return { volume: saved.volume, muted: saved.muted };
  } catch {
    return defaultVolume;
  }
}
