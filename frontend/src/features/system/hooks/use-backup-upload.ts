import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { isApiError } from "../../../shared/api";
import { useViewerScope } from "../../auth";
import type { BackupFileDTO } from "../api/decoders";
import { cancelBackupUpload, completeBackupUpload, createBackupUpload, putBackupUploadChunk } from "../api/endpoints";
import { systemKeys } from "../query-keys";

/** sending：逐块发送，sent 是已发出的字节数；checking：收全了，服务器正在校验文件。 */
export type BackupUploadState = { phase: "idle" } | { phase: "sending" | "checking"; fileName: string; sent: number; total: number };

type Handlers = { onUploaded: (file: BackupFileDTO) => void; onFailed: (error: unknown) => void };

/**
 * 上传一份备份文件：声明大小 → 按服务器给的块大小逐块发送 → 校验并放进列表。同一时间只有一个上传。
 * 取消时中止正在发的块并让服务器删掉已收到的部分；离开页面（组件卸载）同样取消。
 * 成功后刷新备份列表，再把新文件交给调用方（打开恢复确认）。
 */
export function useBackupUpload({ onUploaded, onFailed }: Handlers) {
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const [state, setState] = useState<BackupUploadState>({ phase: "idle" });
  const active = useRef<{ controller: AbortController; id: string | null } | null>(null);
  const handlers = useRef({ onUploaded, onFailed });
  useEffect(() => {
    handlers.current = { onUploaded, onFailed };
  });

  const cancel = useCallback(() => {
    const current = active.current;
    if (current === null) return;
    active.current = null;
    current.controller.abort();
    if (current.id !== null) void cancelBackupUpload(current.id).catch(() => undefined);
    setState({ phase: "idle" });
  }, []);

  useEffect(() => cancel, [cancel]);

  const start = useCallback(
    async (file: File) => {
      if (active.current !== null) return;
      const job = { controller: new AbortController(), id: null as string | null };
      active.current = job;
      const { signal } = job.controller;
      const stillMine = () => active.current === job && scope.isCurrent();
      setState({ phase: "sending", fileName: file.name, sent: 0, total: file.size });
      try {
        const { data: upload } = await createBackupUpload(file.size);
        // 建会话期间已取消：会话已在服务器上建好，这里补删。
        if (active.current !== job) {
          void cancelBackupUpload(upload.id).catch(() => undefined);
          return;
        }
        job.id = upload.id;
        let offset = 0;
        while (offset < file.size) {
          const chunk = file.slice(offset, offset + upload.chunk_size);
          const base = offset;
          await putBackupUploadChunk(upload.id, offset, chunk, signal, (fraction) => {
            if (stillMine()) setState({ phase: "sending", fileName: file.name, sent: base + Math.round(fraction * chunk.size), total: file.size });
          });
          offset += chunk.size;
        }
        if (!stillMine()) return;
        setState({ phase: "checking", fileName: file.name, sent: file.size, total: file.size });
        const { data: published } = await completeBackupUpload(upload.id);
        if (!stillMine()) return;
        active.current = null;
        setState({ phase: "idle" });
        await queryClient.invalidateQueries({ queryKey: systemKeys.backups(scope.generation) });
        handlers.current.onUploaded(published);
      } catch (error) {
        if (active.current !== job) return;
        active.current = null;
        setState({ phase: "idle" });
        if (isApiError(error) && error.failure.kind === "aborted") return;
        // 校验不过时服务器已删掉临时文件；其他失败（断网、空间不足）由这里请服务器清理。
        if (job.id !== null) void cancelBackupUpload(job.id).catch(() => undefined);
        handlers.current.onFailed(error);
      }
    },
    [queryClient, scope],
  );

  return { state, start, cancel };
}
