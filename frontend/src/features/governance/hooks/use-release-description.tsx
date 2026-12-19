import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useState } from "react";
import { mediaTextLangOf } from "../../../shared/api/media-text";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { failureToast, useToast } from "../../../shared/ui";
import type { AlbumDescriptionControls } from "../../catalog";
import { useViewerScope } from "../../auth";
import { fetchReleaseDescriptionModel, putReleaseDescription, rejectReleaseDescription, startReleaseDescriptionModel } from "../api/endpoints";
import { governanceKeys } from "../query-keys";
import { useDescriptionModel } from "../../../shared/lib/use-description-model";
import { ModelFillAction } from "../../../shared/ui/media-text";
import { governanceFailureMessages } from "../components/governance-messages";
import { UndoOperationButton } from "../components/undo-operation-button";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

/**
 * 管理员对一个版本介绍的写入：保存手动介绍、标记介绍有误。都带版本详情读到的版本号与一个幂等键；
 * 成功后整体刷新（专辑页与 Subsonic 读到的都要换），顶部提示带“撤销”；失败用错误提示（版本号过期等后端的说明）。
 * 标记有误之后、刷新回来之前先不显示这段介绍。
 * “模型补全”：可以补时排进去；模型写好或搁置后整体刷新，换上写好的介绍。
 */
export function useReleaseDescription({ releaseId, revision }: { releaseId: string; revision: number }): AlbumDescriptionControls {
  const m = useMessages(governanceMessages);
  const toast = useToast();
  const queryClient = useQueryClient();
  const scope = useViewerScope();
  const [saving, setSaving] = useState(false);
  const [hidden, setHidden] = useState(false);
  const toastKey = `description:${releaseId}`;

  const fail = useCallback(
    (cause: unknown) => {
      if (scope.isCurrent()) toast.show(failureToast(cause, { context: "write", messages: governanceFailureMessages, key: toastKey }));
    },
    [scope, toast, toastKey],
  );

  const done = useCallback(
    (operationId: string, message: string) => {
      if (!scope.isCurrent()) return;
      toast.show({ key: toastKey, tone: "success", message, action: <UndoOperationButton operationId={operationId} /> });
    },
    [scope, toast, toastKey],
  );

  const save = useCallback(
    async (text: string) => {
      setSaving(true);
      try {
        const response = await putReleaseDescription(releaseId, { expectedRevision: revision, text, lang: mediaTextLangOf(text) }, newIdempotencyKey());
        await queryClient.invalidateQueries();
        done(response.data.operation_id, m.descriptionSaved);
        return true;
      } catch (cause) {
        fail(cause);
        return false;
      } finally {
        if (scope.isCurrent()) setSaving(false);
      }
    },
    [releaseId, revision, queryClient, done, fail, scope, m],
  );

  const reject = useCallback(() => {
    setHidden(true);
    rejectReleaseDescription(releaseId, revision, newIdempotencyKey())
      .then(async (response) => {
        await queryClient.invalidateQueries();
        done(response.data.operation_id, m.descriptionRejected);
      })
      .catch(fail)
      .finally(() => {
        if (scope.isCurrent()) setHidden(false);
      });
  }, [releaseId, revision, queryClient, done, fail, scope, m]);

  const settleModel = useCallback(() => void queryClient.invalidateQueries(), [queryClient]);
  const descriptionModel = useDescriptionModel({
    queryKey: governanceKeys.releaseDescriptionModel(scope.generation, releaseId),
    fetch: (signal) => fetchReleaseDescriptionModel(releaseId, signal),
    start: () => startReleaseDescriptionModel(releaseId),
    onSettled: settleModel,
    onStartFailed: fail,
  });
  return { save, saving, reject, hidden, extraActions: <ModelFillAction controls={descriptionModel} /> };
}
