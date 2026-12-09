import { decode as d } from "../../../shared/api";
import type { Turn } from "../run/reduce";

// 管家给出的歌单草稿（draft_playlist 成功调用的结果）。后端不存草稿：版本号与改动由这里按同一会话里同一 draft_id 的历次调用算出，
// 刷新页面后从对话记录还原。

/** 一份草稿最多的曲目数（与工具的上限一致）。 */
export const MAX_DRAFT_TRACKS = 200;

const draftShape = d.object({
  draft_id: d.uuid(),
  title: d.string({ min: 1, max: 400 }),
  note: d.optional(d.nullable(d.string({ max: 1200 }))),
  track_ids: d.array(d.uuid(), { min: 1, max: MAX_DRAFT_TRACKS }),
  track_count: d.integer({ min: 1, max: MAX_DRAFT_TRACKS }),
  duration_seconds: d.number({ min: 0 }),
});
const draftOutputDecoder: d.Decoder<d.Infer<typeof draftShape>> = (input, path) => {
  const value = draftShape(input, path);
  if (new Set(value.track_ids.map((id) => id.toLowerCase())).size !== value.track_ids.length) throw new d.DecodeError(`${path}.track_ids`, "有重复的曲目");
  if (value.track_count !== value.track_ids.length) throw new d.DecodeError(`${path}.track_count`, "与 track_ids 的数目不一致");
  return value;
};
const decodeDraftOutput = d.defineDecoder(draftOutputDecoder);

/**
 * 对话里的一版草稿。key 是“草稿 ID:版本号”（草稿 ID 由后端生成）：流式显示与落库后相同，不同会话之间也不会重复，
 * 读曲目摘要与记“已保存”都按它。previousTrackIds 是同一份草稿上一版的曲目（第 1 版为 null）；supersededBy 是更新它的那一版的版本号（最新一版为 null）。
 */
export type StewardDraftPlaylist = {
  key: string;
  draftId: string;
  title: string;
  note: string;
  trackIds: readonly string[];
  durationSeconds: number;
  version: number;
  previousTrackIds: readonly string[] | null;
  supersededBy: number | null;
};

function draftOf(output: unknown) {
  try {
    return decodeDraftOutput(output);
  } catch {
    return null;
  }
}

/** 索引的键：模型给的调用标识只在一个回合里唯一，再加上回合的键。 */
const indexKey = (turn: Turn, callId: string) => `${turn.key}\u0000${callId}`;

/** 整段对话里的草稿，按回合与调用标识索引；同一 draft_id 按出现顺序编号。 */
export function draftIndexOf(turns: readonly Turn[]): ReadonlyMap<string, StewardDraftPlaylist> {
  const index = new Map<string, StewardDraftPlaylist>();
  const latest = new Map<string, { draft: StewardDraftPlaylist; indexKey: string }>();
  for (const turn of turns) {
    for (const item of turn.items) {
      if (item.name !== "draft_playlist" || item.status !== "succeeded") continue;
      const output = draftOf(item.output);
      if (output === null) continue;
      const draftId = output.draft_id.toLowerCase();
      const before = latest.get(draftId);
      const version = before === undefined ? 1 : before.draft.version + 1;
      const draft: StewardDraftPlaylist = {
        key: `${draftId}:${version}`,
        draftId,
        title: output.title,
        note: output.note ?? "",
        trackIds: output.track_ids,
        durationSeconds: output.duration_seconds,
        version,
        previousTrackIds: before?.draft.trackIds ?? null,
        supersededBy: null,
      };
      if (before !== undefined) index.set(before.indexKey, { ...before.draft, supersededBy: draft.version });
      const key = indexKey(turn, item.callId);
      index.set(key, draft);
      latest.set(draftId, { draft, indexKey: key });
    }
  }
  return index;
}

/** 回合里的草稿，按出现顺序。 */
export function draftsOfTurn(turn: Turn, index: ReadonlyMap<string, StewardDraftPlaylist>): StewardDraftPlaylist[] {
  return turn.items.flatMap((item) => {
    const draft = item.name === "draft_playlist" ? index.get(indexKey(turn, item.callId)) : undefined;
    return draft === undefined ? [] : [draft];
  });
}
