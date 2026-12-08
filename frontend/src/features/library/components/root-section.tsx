import { Plus } from "lucide-react";
import { useState } from "react";
import { Button, QueryContent, SettingsGroup, Skeleton } from "../../../shared/ui";
import type { RootDTO } from "../api/decoders";
import { type RootTarget, useRootCommands } from "../hooks/use-root-commands";
import { useRoots } from "../hooks/use-roots";
import { useBeginScan } from "../hooks/use-scan-commands";
import { AddRootDialog } from "./add-root-dialog";
import { DisableRootDialog } from "./disable-root-dialog";
import { RemoveRootDialog, type RemoveTarget } from "./remove-root-dialog";
import { RootCommandNotice } from "./root-command-notice";
import { RootExclusionsDialog } from "./root-exclusions-dialog";
import { RelocateRootDialog } from "./relocate-root-dialog";
import { RootTable } from "./root-table";
import { StartScanFeedback } from "./start-scan-feedback";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

const toTarget = (root: RootDTO): RootTarget => ({ id: root.id, name: root.name, revision: root.revision });

type RootSectionProps = {
  /** 移除目录之后：专辑、艺人、搜索、收藏与歌单、播放记录都变了，由页面组合各处的缓存刷新（library 不知道这些查询键）。 */
  onContentRemoved?: (() => void) | undefined;
};

/**
 * 音乐目录页的“目录”卡片：标题行的“添加目录…”打开对话框；每个目录一行，停用（确认）、恢复、移除已停用的目录（确认）、改路径与不扫描的文件夹在行尾“更多”里。
 * 改完路径自动开始扫描。命令结果显示在卡片下方（有对话框开着时显示在对话框里）。
 */
export function RootSection({ onContentRemoved }: RootSectionProps = {}) {
  const m = useMessages(libraryMessages);
  const roots = useRoots();
  const commands = useRootCommands({ onContentRemoved });
  const [confirming, setConfirming] = useState<RootTarget | null>(null);
  const [removing, setRemoving] = useState<RemoveTarget | null>(null);
  // 只记目录 ID：对话框里显示的排除项取自列表缓存，增删后跟着刷新。
  const [editingId, setEditingId] = useState<string | null>(null);
  const editing = roots.data?.find((root) => root.id === editingId) ?? null;
  const [relocatingId, setRelocatingId] = useState<string | null>(null);
  const relocating = roots.data?.find((root) => root.id === relocatingId) ?? null;
  const scan = useBeginScan();
  const [adding, setAdding] = useState(false);
  const [path, setPath] = useState("");
  const { state } = commands;

  // 重试成功后和首次提交成功一样清空输入并关闭添加对话框；用户在失败后改了输入，就不动它。
  const retry = () =>
    commands.retry({
      onSucceeded: () => {
        if (state.status === "failed" && state.command.kind === "create" && state.command.path === path.trim()) {
          setPath("");
          setAdding(false);
        }
      },
    });

  return (
    // 页面标题已经是“音乐目录”，这一组只叫“目录”，不重复同一个词。
    <SettingsGroup
      title={m.folders}
      action={
        // 还没有目录时这是第一步，用主要按钮的样子（此时“扫描改动”不可用，页面上仍只有一个主要操作）。
        <Button
          variant={roots.data?.length === 0 ? "primary" : "secondary"}
          icon={<Plus size={16} />}
          onClick={() => {
            commands.dismiss();
            setAdding(true);
          }}
        >
          {m.addFolderEllipsis}
        </Button>
      }
      footer={
        <>
          {/* 对话框打开时，结果与错误显示在对话框里，页面上不重复。 */}
          {!adding && confirming === null && removing === null && editing === null && relocating === null ? (
            <RootCommandNotice state={state} onRetry={retry} onStartScan={() => scan.begin()} />
          ) : null}
          <StartScanFeedback start={scan.start} begin={scan.begin} />
        </>
      }
    >
      <QueryContent query={roots} loading={<Skeleton label={m.loadingRoots} lines={3} />}>
        {(items) =>
          items.length === 0 ? (
            <p>{m.noRootsHint}</p>
          ) : (
            <RootTable
              roots={items}
              busy={state.status === "pending"}
              onDisable={(root) => {
                commands.dismiss();
                setConfirming(toTarget(root));
              }}
              onRestore={(root) => commands.submit({ kind: "restore", root: toTarget(root) })}
              onRemove={(root) => {
                commands.dismiss();
                setRemoving({ ...toTarget(root), trackCount: root.track_count });
              }}
              onEditExclusions={(root) => {
                commands.dismiss();
                setEditingId(root.id);
              }}
              onRelocate={(root) => {
                commands.dismiss();
                scan.start.reset();
                setRelocatingId(root.id);
              }}
            />
          )
        }
      </QueryContent>
      <AddRootDialog open={adding} commands={commands} path={path} onPathChange={setPath} onRetry={retry} onClose={() => setAdding(false)} />
      <DisableRootDialog root={confirming} commands={commands} onClose={() => setConfirming(null)} />
      <RemoveRootDialog root={removing} commands={commands} onClose={() => setRemoving(null)} />
      <RootExclusionsDialog root={editing} commands={commands} onClose={() => setEditingId(null)} />
      <RelocateRootDialog
        root={relocating}
        commands={commands}
        onClose={() => setRelocatingId(null)}
        onRelocated={() => {
          setRelocatingId(null);
          scan.begin();
        }}
      />
    </SettingsGroup>
  );
}
