import { Tags, Undo2 } from "lucide-react";
import { type ReactNode, useState } from "react";
import { ConfirmDialog, FailureNotice, type MenuAction, ToastButton, useMutationToast, useResultToast, useToast, type ToastInput } from "../../../shared/ui";
import type { TagRunDTO } from "../api/decoders";
import type { TagScope } from "../api/endpoints";
import { TrackingLostError, useFollowedTagRun, useTagReleaseState } from "../hooks/use-tag-writeback";
import { tagWritebackMessages } from "../messages";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { failedTotal, startFailureMessages } from "./run-text";
import { type WriteRelease, WriteReleaseDialog } from "./write-release-dialog";

/**
 * 专辑页“更多”菜单“管理”分组里的两项：写入文件标签（打开预览对话框）、恢复原标签（只在写过的专辑出现，先确认）。
 * 写入与恢复在后台运行，这里跟着它直到结束，然后弹出结果：写入的结果带“恢复”（按这次写入恢复）。关掉对话框不影响。
 * 返回菜单项与放在页面上的对话框。
 */
export function useReleaseTagWriteback(release: WriteRelease): { actions: MenuAction[]; panel: ReactNode } {
  const m = useMessages(tagWritebackMessages);
  const state = useTagReleaseState(release.id);
  const [dialog, setDialog] = useState<"write" | "restore" | null>(null);
  const toast = useToast();
  const follow = useFollowedTagRun((ended, restore) => {
    setDialog(null);
    toast.show(resultToast(ended, restore));
  });
  // 跟踪中断（运行已经开始，读不到进度）一律弹出提示并关掉对话框里的等待；开始失败时，对话框关着（从结果提示里点“恢复”）才弹出，开着时显示在对话框里。
  const lost = follow.error instanceof TrackingLostError;
  useMutationToast(follow, {
    failure: !lost && dialog === null ? { title: follow.variables?.kind === "restore" ? m.restoreStartFailed : m.startFailed, messages: startFailureMessages() } : false,
  });
  useResultToast(follow.error, () => (lost ? { tone: "warning", message: m.trackingLost } : null));
  const active = follow.active;
  const starting = follow.isPending && active === null;
  const begin = (kind: "write" | "restore", target: TagScope) => follow.mutate({ kind, target });

  const written = state.data?.written === true;
  const restorable = state.data?.restorable_files ?? 0;
  const actions: MenuAction[] = [
    {
      id: "tag-writeback",
      label: m.writeTags,
      icon: <Tags size={16} />,
      onSelect: () => {
        follow.reset();
        setDialog("write");
      },
    },
    ...(written
      ? [
          {
            id: "tag-restore",
            label: m.restoreTags,
            icon: <Undo2 size={16} />,
            onSelect: () => {
              follow.reset();
              setDialog("restore");
            },
          },
        ]
      : []),
  ];

  const panel = (
    <>
      <WriteReleaseDialog
        open={dialog === "write"}
        release={release}
        run={active?.kind === "write" ? active : null}
        starting={starting}
        startError={follow.isError && !lost ? follow.error : null}
        onWrite={() => begin("write", { type: "release", release_id: release.id })}
        onClose={() => setDialog(null)}
      />
      <ConfirmDialog
        open={dialog === "restore"}
        title={m.restoreQuestion(release.title)}
        confirmLabel={active?.kind === "restore" ? m.restoring : m.restoreFiles(restorable)}
        pending={follow.isPending}
        confirmDisabled={restorable === 0}
        error={follow.isError && !lost ? <FailureNotice error={follow.error} context="write" title={m.restoreStartFailed} messages={startFailureMessages()} /> : undefined}
        onCancel={() => setDialog(null)}
        onConfirm={() => begin("restore", { type: "release", release_id: release.id })}
      >
        <p>{restorable === 0 ? m.restoreNothing : m.restoreBody}</p>
      </ConfirmDialog>
    </>
  );
  return { actions, panel };
}

/** 一次单张写入或恢复结束后的提示：写入成功带“恢复”；有没写成的用警告色；停止与失败写清已经写了多少。 */
function resultToast(run: TagRunDTO, restore: (runId: string) => void): ToastInput {
  const m = messagesFor(tagWritebackMessages);
  if (run.kind === "restore") {
    const superseded = run.skipped["superseded"] ?? 0;
    const failed = failedTotal(run);
    if (run.state === "failed") return { tone: "error", message: m.restoreFailed };
    if (run.state === "canceled") return { tone: "info", message: m.restoreStopped(run.changed_files) };
    if (failed > 0) return { tone: "warning", message: m.restoredPartly(run.changed_files, failed) };
    if (run.changed_files === 0) return { tone: "info", message: superseded > 0 ? m.nothingRestoredSuperseded(superseded) : m.nothingRestored };
    return { tone: "success", message: superseded > 0 ? m.restoredSkipped(run.changed_files, superseded) : m.restored(run.changed_files) };
  }
  if (run.state === "failed") return { tone: "error", message: m.writeFailed };
  if (run.state === "canceled") return { tone: "info", message: m.writeStopped(run.changed_files) };
  const failed = failedTotal(run);
  const undo = run.restorable ? <ToastButton onClick={() => restore(run.id)}>{m.undoWrite}</ToastButton> : undefined;
  if (failed > 0) return { tone: "warning", message: m.writtenPartly(run.changed_files, failed), ...(undo === undefined ? {} : { action: undo }) };
  if (run.changed_files === 0) return { tone: "info", message: m.nothingWritten };
  return { tone: "success", message: m.written(run.changed_files), ...(undo === undefined ? {} : { action: undo }) };
}
