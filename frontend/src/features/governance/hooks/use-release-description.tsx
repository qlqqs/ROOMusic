import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useMemo, useState } from "react";
import type { MediaLang } from "../../../shared/api/media-text";
import { newIdempotencyKey } from "../../../shared/lib/ids";
import { failureToast, useToast } from "../../../shared/ui";
import type { AlbumDescriptionControls } from "../../catalog";
import { useViewerScope } from "../../auth";
import { fetchReleaseDescription, putReleaseDescription, rejectReleaseDescription } from "../api/endpoints";
import { governanceFailureMessages } from "../components/governance-messages";
import { UndoOperationButton } from "../components/undo-operation-button";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";
import { governanceKeys } from "../query-keys";

/**
 * 管理员对一个版本介绍的写入：按语言保存手动介绍、标记正在显示的那份有误。都带版本详情读到的版本号与一个幂等键；
 * 成功后整体刷新（专辑页与 Subsonic 读到的都要换），顶部提示带“撤销”；失败用错误提示（版本号过期等后端的说明）。
 * 标记有误之后、刷新回来之前先不显示这段介绍。编辑时切换语言，按语言读这个版本当前的那份（按版本号缓存）。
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

  const load = useCallback(
    async (lang: MediaLang) => {
      const response = await queryClient.fetchQuery({
        queryKey: governanceKeys.releaseDescription(scope.generation, releaseId, lang, revision),
        queryFn: ({ signal }) => fetchReleaseDescription(releaseId, lang, signal),
        staleTime: 30_000,
      });
      return response.data.description?.text ?? null;
    },
    [queryClient, scope.generation, releaseId, revision],
  );

  const save = useCallback(
    async (text: string, lang: MediaLang) => {
      setSaving(true);
      try {
        const response = await putReleaseDescription(releaseId, { expectedRevision: revision, text, lang }, newIdempotencyKey());
        // 有意整体刷新：介绍出现在专辑页、管理列表与操作记录里，逐类列键容易漏。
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

  const reject = useCallback((lang: MediaLang) => {
    setHidden(true);
    rejectReleaseDescription(releaseId, { expectedRevision: revision, lang }, newIdempotencyKey())
      .then(async (response) => {
        // 有意整体刷新，理由同上。
        await queryClient.invalidateQueries();
        done(response.data.operation_id, m.descriptionRejected);
      })
      .catch(fail)
      .finally(() => {
        if (scope.isCurrent()) setHidden(false);
      });
  }, [releaseId, revision, queryClient, done, fail, scope, m]);

  return useMemo(() => ({ save, saving, load, reject, hidden }), [save, saving, load, reject, hidden]);
}
