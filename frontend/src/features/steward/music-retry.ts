export const musicRetryPendingCode = "musicbrainz_retry_pending";
export const musicRetryFailedCode = "musicbrainz_retry_failed";

export function isMusicRead(name: string): boolean {
  return name === "search_music_metadata" || name === "get_music_metadata";
}

export function musicRetryAt(output: unknown): string | undefined {
  if (typeof output !== "object" || output === null || !("retry_at" in output)) return undefined;
  const at = output.retry_at;
  return typeof at === "string" && Number.isFinite(Date.parse(at)) ? at : undefined;
}

/** 聊天事件与保存的步骤共用补查状态。只有 MusicBrainz 读取会带这些标记。 */
export function musicRetryState(name: string, errorCode: string | null, output: unknown): "pending" | "complete" | "failed" | null {
  if (!isMusicRead(name)) return null;
  if (errorCode === musicRetryPendingCode) return "pending";
  if (errorCode === musicRetryFailedCode) return "failed";
  return typeof output === "object" && output !== null && "retried" in output && output.retried === true ? "complete" : null;
}
