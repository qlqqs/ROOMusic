import { type FormEvent, type ReactNode, useId, useRef, useState } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { Button, ConfirmDialog, DialogBody, DialogFooter, DialogHeader, FailureNotice, type MenuAction, ModalDialog, Notice, TextField } from "../../../shared/ui";
import type { ConversationDTO } from "../api/decoders";
import { useDeleteConversation, usePatchConversation } from "../hooks/use-conversations";
import { stopRun } from "../run/run-store";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** 会话的显示名；没有标题时显示“新对话”（标题在发第一条消息时由后端取前 32 个字）。 */
export function titleOf(conversation: Pick<ConversationDTO, "title">): string {
  return conversation.title === "" ? messagesFor(stewardMessages).untitled : conversation.title;
}

type Target = Pick<ConversationDTO, "id" | "title">;

/**
 * 一个会话的“改名”“删除”：返回菜单项与对话框。正在回答的会话删除前要先停止：确认框改成“停止回答”。
 * running 是本页正在跑或后端标着正在回答。
 */
export function useConversationActions({ onDeleted }: { onDeleted: (id: string) => void }): {
  actionsFor: (conversation: Target, running: boolean) => MenuAction[];
  dialogs: ReactNode;
} {
  const m = useMessages(stewardMessages);
  const [renaming, setRenaming] = useState<Target | null>(null);
  const [deleting, setDeleting] = useState<{ target: Target; running: boolean } | null>(null);
  const remove = useDeleteConversation();
  const actionsFor = (conversation: Target, running: boolean): MenuAction[] => [
    { id: "rename", label: m.rename, onSelect: () => setRenaming(conversation) },
    {
      id: "delete",
      label: m.delete,
      danger: true,
      onSelect: () => {
        remove.reset();
        setDeleting({ target: conversation, running });
      },
    },
  ];
  const busy = isHttpFailure(failureOf(remove.error), 409, "conversation_busy");
  const dialogs = (
    <>
      {/* 以会话为 key：每次打开都用当前标题填好输入框，上一次的错误不带过来。 */}
      <RenameDialog key={renaming?.id ?? ""} target={renaming} onClose={() => setRenaming(null)} />
      <ConfirmDialog
        open={deleting !== null}
        title={deleting?.running === true ? m.conversationBusy : m.deleteConversation}
        confirmLabel={deleting?.running === true ? m.stopAnswer : m.delete}
        pending={remove.isPending}
        error={
          remove.error === null ? undefined : busy ? (
            <Notice tone="warning">{m.stopFirst}</Notice>
          ) : (
            <FailureNotice error={remove.error} context="write" />
          )
        }
        onCancel={() => setDeleting(null)}
        onConfirm={() => {
          if (deleting === null) return;
          if (deleting.running) {
            stopRun(deleting.target.id);
            setDeleting(null);
            return;
          }
          const { id } = deleting.target;
          remove.mutate(id, {
            onSuccess: () => {
              setDeleting(null);
              onDeleted(id);
            },
          });
        }}
      >
        {deleting === null ? null : deleting.running ? (
          <p>{m.stopBeforeDelete(titleOf(deleting.target))}</p>
        ) : (
          <p>{m.deleteConversationBody(titleOf(deleting.target))}</p>
        )}
      </ConfirmDialog>
    </>
  );
  return { actionsFor, dialogs };
}

function RenameDialog({ target, onClose }: { target: Target | null; onClose: () => void }) {
  const m = useMessages(stewardMessages);
  const titleId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const patch = usePatchConversation();
  const [value, setValue] = useState(target?.title ?? "");
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (target === null) return;
    patch.mutate({ id: target.id, patch: { title: value.trim() } }, { onSuccess: onClose });
  };
  return (
    <ModalDialog open={target !== null} titleId={titleId} initialFocus={inputRef} size="sm" onRequestClose={() => (patch.isPending ? undefined : onClose())}>
      <form onSubmit={submit}>
        <DialogHeader titleId={titleId} title={m.rename} onClose={onClose} closeDisabled={patch.isPending} />
        <DialogBody>
          <TextField ref={inputRef} label={m.titleLabel} value={value} maxLength={200} onChange={(event) => setValue(event.target.value)} description={m.untitledHint} />
          {patch.error === null ? null : <FailureNotice error={patch.error} context="write" />}
        </DialogBody>
        <DialogFooter>
          <Button onClick={onClose} disabled={patch.isPending}>
            {m.cancel}
          </Button>
          <Button type="submit" variant="primary" busy={patch.isPending}>
            {m.save}
          </Button>
        </DialogFooter>
      </form>
    </ModalDialog>
  );
}
