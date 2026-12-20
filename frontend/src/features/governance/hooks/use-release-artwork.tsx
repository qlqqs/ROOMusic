import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef } from "react";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { failureToast, useToast } from "../../../shared/ui";
import { useViewerScope } from "../../auth";
import type { ReleaseArtworkResultDTO } from "../api/decoders";
import { clearReleaseArtwork, fetchReleaseAttachments, setReleaseArtwork, uploadReleaseArtwork } from "../api/endpoints";
import { governanceFailureMessages } from "../components/governance-messages";
import { UndoOperationButton } from "../components/undo-operation-button";
import { governanceKeys } from "../query-keys";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

/** 一次封面写入：附图（库根与相对路径）、本地图片，或清除手动封面、恢复自动。 */
export type ArtworkChange = { kind: "attachment"; rootId: string; path: string } | { kind: "upload"; file: File } | { kind: "clear" };

/** 一个发行的图片附件与当前手动封面（仅管理员）；enabled 为 false 时不读取（对话框关着时）。每次打开都重新读，版本号要是最新的。 */
export function useReleaseAttachments(releaseId: string, enabled: boolean) {
  const { generation } = useViewerScope();
  return useQuery({
    queryKey: governanceKeys.releaseAttachments(generation, releaseId),
    queryFn: ({ signal }) => fetchReleaseAttachments(releaseId, signal),
    select: (response) => response.data,
    staleTime: 0,
    enabled,
  });
}

/**
 * 写封面：带附图列表读到的版本号与一个幂等键（结果不确定后的重试沿用同一个键）。成功后整体刷新（封面在列表、专辑页、待处理里都要换），
 * 顶部提示带“撤销”；失败用错误提示（版本号过期、图片不合格等后端的说明）。
 */
export function useReleaseArtworkWrite(releaseId: string, onDone?: () => void) {
  const m = useMessages(governanceMessages);
  const toast = useToast();
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const key = useRef<{ change: ArtworkChange; key: string } | null>(null);
  return useMutation({
    mutationFn: ({ change, revision }: { change: ArtworkChange; revision: number }): Promise<{ data: ReleaseArtworkResultDTO }> => {
      if (key.current?.change !== change) key.current = { change, key: newIdempotencyKey() };
      const idempotencyKey = key.current.key;
      switch (change.kind) {
        case "attachment":
          return setReleaseArtwork(releaseId, { expectedRevision: revision, rootId: change.rootId, path: change.path }, idempotencyKey);
        case "upload":
          return uploadReleaseArtwork(releaseId, { expectedRevision: revision, file: change.file }, idempotencyKey);
        case "clear":
          return clearReleaseArtwork(releaseId, revision, idempotencyKey);
      }
    },
    onSuccess: (response, { change }) => {
      key.current = null;
      if (!scope.isCurrent()) return;
      // 有意整体刷新：封面出现在专辑页、各种列表与 Subsonic 读到的数据里，逐类列键容易漏。
      void queryClient.invalidateQueries();
      toast.show({
        key: `cover:${releaseId}`,
        tone: "success",
        message: change.kind === "clear" ? m.coverResetDone : m.coverDone,
        action: <UndoOperationButton operationId={response.data.operation_id} />,
      });
      onDone?.();
    },
    onError: (error) => {
      if (!scope.isCurrent()) return;
      toast.show(failureToast(error, { context: "write", messages: governanceFailureMessages, key: `cover:${releaseId}` }));
    },
  });
}
