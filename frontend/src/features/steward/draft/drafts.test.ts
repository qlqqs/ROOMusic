import { describe, expect, it } from "vitest";
import { draftOutput, draftPlaylistId } from "../../../test/steward-draft-data";
import type { StepItem, Turn } from "../run/reduce";
import { draftIndexOf, draftsOfTurn } from "./drafts";

const firstId = "00000000-0000-4000-8000-000000000001";
const secondId = "00000000-0000-4000-8000-000000000002";
const separateId = "00000000-0000-4000-8000-000000000098";

function call(callId: string, output: unknown, overrides: Partial<StepItem> = {}): StepItem {
  return { callId, name: "draft_playlist", input: {}, status: "succeeded", output, errorCode: null, durationMs: 25, executed: true, textsBefore: 0, ...overrides };
}

function turn(key: string, ...items: StepItem[]): Turn {
  return { key, userText: "生成歌单", items, texts: [], citations: [], usage: [], startedAt: null, endedAt: null };
}

describe("管家歌单草稿版本", () => {
  it("同一草稿跨回合连续编号，保留上一版曲目和直接取代它的版本", () => {
    const first = turn("first", call("a", draftOutput([firstId, secondId])));
    const second = turn("second",
      call("b", draftOutput([secondId])),
      call("other", draftOutput([firstId], separateId)),
      call("c", draftOutput([secondId, firstId])),
    );
    const index = draftIndexOf([first, second]);

    expect(draftsOfTurn(first, index)).toMatchObject([
      { key: `${draftPlaylistId}:1`, draftId: draftPlaylistId, version: 1, previousTrackIds: null, supersededBy: 2 },
    ]);
    expect(draftsOfTurn(second, index)).toMatchObject([
      { key: `${draftPlaylistId}:2`, draftId: draftPlaylistId, version: 2, previousTrackIds: [firstId, secondId], supersededBy: 3 },
      { key: `${separateId}:1`, draftId: separateId, version: 1, previousTrackIds: null, supersededBy: null },
      { key: `${draftPlaylistId}:3`, draftId: draftPlaylistId, version: 3, previousTrackIds: [secondId], supersededBy: null },
    ]);
  });

  it("两个回合复用模型调用标识时，各自保留正确版本并统一草稿 ID 的大小写", () => {
    const draftId = "00000000-0000-4000-8000-0000000000ab";
    const first = turn("first", call("repeated", draftOutput([firstId], draftId.toUpperCase())));
    const second = turn("second", call("repeated", draftOutput([secondId], draftId)));
    const index = draftIndexOf([first, second]);

    expect(draftsOfTurn(first, index)).toMatchObject([
      { key: `${draftId}:1`, draftId, version: 1, trackIds: [firstId], previousTrackIds: null, supersededBy: 2 },
    ]);
    expect(draftsOfTurn(second, index)).toMatchObject([
      { key: `${draftId}:2`, draftId, version: 2, trackIds: [secondId], previousTrackIds: [firstId], supersededBy: null },
    ]);
  });

  it("失败、执行中、输出无效及其他工具的调用不占草稿版本", () => {
    const output = draftOutput([firstId]);
    const first = turn("first", call("first-call", output));
    const second = turn("second",
      call("failed", output, { status: "failed", errorCode: "not_found" }),
      call("running", output, { status: "running" }),
      call("malformed-json", "{\"draft_id\":"),
      call("invalid-id", { ...output, track_ids: ["invalid"] }),
      call("empty-list", { ...output, track_ids: [] }),
      call("other-tool", output, { name: "find_tracks" }),
      call("next-call", draftOutput([secondId])),
    );
    const index = draftIndexOf([first, second]);
    expect(draftsOfTurn(first, index)).toMatchObject([{ key: `${draftPlaylistId}:1`, version: 1, supersededBy: 2 }]);
    expect(draftsOfTurn(second, index)).toMatchObject([
      { key: `${draftPlaylistId}:2`, version: 2, previousTrackIds: [firstId], trackIds: [secondId], supersededBy: null },
    ]);
  });

  const trackId = "00000000-0000-4000-8000-0000000000af";
  it.each([
    { reason: "大小写不同的重复曲目", output: draftOutput([trackId, trackId.toUpperCase()]) },
    { reason: "曲数和列表长度不一致", output: { ...draftOutput([trackId]), track_count: 2 } },
  ])("忽略含$reason的成功输出", ({ output }) => {
    const invalid = turn("invalid", call("invalid", output));
    const valid = turn("valid", call("valid", draftOutput([trackId])));
    const index = draftIndexOf([invalid, valid]);

    expect(draftsOfTurn(invalid, index)).toEqual([]);
    expect(draftsOfTurn(valid, index)).toMatchObject([{ key: `${draftPlaylistId}:1`, version: 1, previousTrackIds: null }]);
  });
});
