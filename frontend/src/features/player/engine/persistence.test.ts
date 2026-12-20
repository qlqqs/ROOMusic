import { describe, expect, it } from "vitest";
import { memoryStorage } from "../../../test/memory-storage";
import { defaultVolume, loadVolume, VOLUME_STORAGE_KEY } from "./persistence";

describe("音量偏好", () => {
  it("读回旧版本的偏好；没有、损坏、越界或存储不可用时用默认值", () => {
    expect(loadVolume(memoryStorage())).toEqual(defaultVolume);
    expect(loadVolume(memoryStorage({ [VOLUME_STORAGE_KEY]: JSON.stringify({ version: 1, volume: 0.4, muted: true }) }))).toEqual({ volume: 0.4, muted: true });
    expect(loadVolume(memoryStorage({ [VOLUME_STORAGE_KEY]: "坏" }))).toEqual(defaultVolume);
    expect(loadVolume(memoryStorage({ [VOLUME_STORAGE_KEY]: JSON.stringify({ version: 1, volume: 7, muted: false }) }))).toEqual(defaultVolume);
    expect(loadVolume(memoryStorage({ [VOLUME_STORAGE_KEY]: JSON.stringify({ version: 2, volume: 0.5, muted: false }) }))).toEqual(defaultVolume);
    expect(loadVolume(null)).toEqual(defaultVolume);
  });
});
