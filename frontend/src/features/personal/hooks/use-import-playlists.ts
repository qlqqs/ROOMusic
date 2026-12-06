import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useRef, useState } from "react";
import { failureOf, isOutcomeUncertain } from "../../../shared/api";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { useViewerScope } from "../../auth";
import type { PlaylistImportedDTO } from "../api/decoders";
import { importPlaylist } from "../api/playlists";
import { personalKeys } from "../query-keys";
import { usePersonalNotify } from "../sync";

export type ImportJob =
  | { id: string; file: File; key: string; status: "waiting" | "pending" }
  | { id: string; file: File; key: string; status: "done"; result: PlaylistImportedDTO }
  /** uncertain 为 true 时服务端可能已经建好：只能用同一个键重试。 */
  | { id: string; file: File; key: string; status: "failed"; error: unknown; uncertain: boolean };

/**
 * 导入一批 M3U 文件：按选择的顺序逐个上传，每个文件是一次独立的意图（一个幂等键），一个失败不影响其余的。
 * 结果不确定的文件“重试”沿用同一个键与同一个文件。每建好一个歌单就让歌单查询失效并通知其他标签页。
 */
export function useImportPlaylists() {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const notify = usePersonalNotify();
  const [jobs, setJobs] = useState<readonly ImportJob[]>([]);
  const queue = useRef<ImportJob[]>([]);
  const running = useRef(false);

  const update = useCallback((next: ImportJob) => setJobs((current) => current.map((job) => (job.id === next.id ? next : job))), []);

  const drain = useCallback(async () => {
    if (running.current) return;
    running.current = true;
    for (let job = queue.current.shift(); job !== undefined; job = queue.current.shift()) {
      if (!scope.isCurrent()) break;
      const { id, file, key } = job;
      update({ id, file, key, status: "pending" });
      try {
        const response = await importPlaylist(file, key);
        if (!scope.isCurrent()) break;
        update({ id, file, key, status: "done", result: response.data });
        notify("playlists");
        void queryClient.invalidateQueries({ queryKey: personalKeys.playlists(scope.generation) });
      } catch (error) {
        if (!scope.isCurrent()) break;
        update({ id, file, key, status: "failed", error, uncertain: isOutcomeUncertain(failureOf(error)) });
      }
    }
    queue.current = [];
    running.current = false;
  }, [notify, queryClient, scope, update]);

  const start = useCallback(
    (files: readonly File[]) => {
      const added = files.map((file): ImportJob => ({ id: newIdempotencyKey(), file, key: newIdempotencyKey(), status: "waiting" }));
      queue.current.push(...added);
      setJobs((current) => [...current, ...added]);
      void drain();
    },
    [drain],
  );

  const retry = useCallback(
    (job: ImportJob) => {
      const again: ImportJob = { id: job.id, file: job.file, key: job.key, status: "waiting" };
      update(again);
      queue.current.push(again);
      void drain();
    },
    [drain, update],
  );

  const reset = useCallback(() => {
    queue.current = [];
    setJobs([]);
  }, []);

  const busy = jobs.some((job) => job.status === "waiting" || job.status === "pending");
  return { jobs, busy, start, retry, reset };
}
