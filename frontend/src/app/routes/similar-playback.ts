import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { failureOf } from "../../shared/api";
import { failureToast, useToast } from "../../shared/ui";
import { fetchSimilarTracks, type SimilarStart } from "../../features/catalog";
import { useSonicAvailable } from "../../features/library";
import { usePlaybackCapabilities, usePlayerEngine } from "../../features/player";
import { messagesFor } from "../../shared/i18n";
import { queueFullText } from "./track-actions";
import { playerTrackOfSummary, unplayableReason } from "./track-playback";
import { routeMessages } from "./messages";

/** “播放相似曲目”一次放进队列的首数。 */
export const SIMILAR_QUEUE_SIZE = 50;

const TOAST_KEY = "similar-playback";

type SimilarPlayback = {
  /** 相似功能可用（声音分析在运行）：不可用时入口不出现。 */
  available: boolean;
  /** 正在读取的起点；没有在读是 null。 */
  pending: SimilarStart | null;
  /** 读一次相似曲目，去掉这个浏览器放不了的，替换当前队列开始播放。结果与失败用顶部提示。 */
  start: (start: SimilarStart) => void;
};

function pendingText(type: SimilarStart["type"]): string {
  const m = messagesFor(routeMessages);
  return type === "track" ? m.similarPendingTrack : type === "album" ? m.similarPendingAlbum : m.similarPendingArtist;
}

/**
 * 曲目、专辑与艺人的“播放相似曲目”：一次性取 50 首，替换当前队列开始播放（不改变随机与循环设置）。
 * 起点还没分析时提示稍后再试（服务端已把它排到前面先分析）；一首都放不了或读取失败时当前队列不变。
 */
export function useSimilarPlayback(): SimilarPlayback {
  const engine = usePlayerEngine();
  const capability = usePlaybackCapabilities();
  const available = useSonicAvailable();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [pending, setPending] = useState<SimilarStart | null>(null);
  const busy = useRef(false);
  function start(target: SimilarStart) {
    const table = capability.data;
    if (table === undefined || busy.current) return;
    const m = messagesFor(routeMessages);
    busy.current = true;
    setPending(target);
    fetchSimilarTracks(target, SIMILAR_QUEUE_SIZE)
      .then(({ data }) => {
        const tracks = data.tracks.map(playerTrackOfSummary).filter((track) => unplayableReason(track, true, table) === null);
        if (tracks.length === 0) {
          toast.show({ key: TOAST_KEY, tone: "info", message: m.similarNone });
          return;
        }
        if (engine.playTracks(tracks) === "queue_full") toast.show({ key: TOAST_KEY, tone: "warning", message: queueFullText() });
      })
      .catch((error: unknown) => {
        const failure = failureOf(error);
        if (failure?.kind === "http" && failure.code === "sonic_pending") {
          toast.show({ key: TOAST_KEY, tone: "info", message: pendingText(target.type) });
          return;
        }
        if (failure?.kind === "http" && failure.code === "sonic_unavailable") {
          // 分析刚被关闭：刷新进度，入口随之隐藏。
          void queryClient.invalidateQueries({ predicate: (query) => query.queryKey.includes("audio-analysis") });
          toast.show({ key: TOAST_KEY, tone: "info", message: m.similarUnavailable });
          return;
        }
        if (failure?.kind === "aborted") return;
        toast.show(failureToast(error, { title: m.similarFailed, key: TOAST_KEY }));
      })
      .finally(() => {
        busy.current = false;
        setPending(null);
      });
  }
  return { available, pending, start };
}
