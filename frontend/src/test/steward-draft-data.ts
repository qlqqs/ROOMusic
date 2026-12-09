export const draftPlaylistId = "00000000-0000-4000-8000-000000000099";
export const draftTitle = "合成雨天歌单";

export function draftOutput(trackIds: readonly string[], draftId = draftPlaylistId) {
  return {
    draft_id: draftId,
    title: draftTitle,
    note: "安静的纯音乐",
    track_ids: trackIds,
    track_count: trackIds.length,
    duration_seconds: 120 * trackIds.length,
  };
}
