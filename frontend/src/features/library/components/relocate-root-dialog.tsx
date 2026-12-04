import { useId, useState } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, FailureNotice, ModalDialog } from "../../../shared/ui";
import type { RootDTO } from "../api/decoders";
import type { RootCommands } from "../hooks/use-root-commands";
import { FolderBrowser } from "./folder-browser";
import { relocateFailureMessages } from "./root-messages";
import styles from "./relocate-root-dialog.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

type RelocateRootDialogProps = {
  /** 要改路径的目录（取自目录列表的缓存，revision 跟着列表刷新）；null 表示对话框关闭。 */
  root: RootDTO | null;
  commands: RootCommands;
  onClose: () => void;
  /** 改路径成功：对话框由调用方关闭，结果留在页面上。 */
  onRelocated: () => void;
};

/**
 * 改目录路径：用文件夹浏览器（从 `/` 开始，与添加目录相同）选新位置，选中后显示所选路径，点“确定”提交。
 * 失败显示在对话框里，只针对当时提交的那个路径；结果不确定时可以用同一个键重试。提交中不能关闭；取消时清除命令状态。
 */
export function RelocateRootDialog({ root, commands, onClose, onRelocated }: RelocateRootDialogProps) {
  const titleId = useId();
  const pending = commands.state.status === "pending";
  const close = () => {
    if (pending) return;
    commands.dismiss();
    onClose();
  };
  return (
    <ModalDialog open={root !== null} titleId={titleId} size="md" onRequestClose={close}>
      {root === null ? null : <RelocateBody root={root} titleId={titleId} commands={commands} onCancel={close} onRelocated={onRelocated} />}
    </ModalDialog>
  );
}

type RelocateBodyProps = {
  root: RootDTO;
  titleId: string;
  commands: RootCommands;
  onCancel: () => void;
  onRelocated: () => void;
};

function RelocateBody({ root, titleId, commands, onCancel, onRelocated }: RelocateBodyProps) {
  const m = useMessages(libraryMessages);
  const [selected, setSelected] = useState<string | null>(null);
  const browserId = useId();
  const { state } = commands;
  const pending = state.status === "pending";
  const failed = state.status === "failed" && state.command.kind === "relocate" && state.command.path === selected ? state : null;
  const callbacks = { onSucceeded: onRelocated };

  const submit = () => {
    if (pending || selected === null) return;
    commands.submit({ kind: "relocate", root: { id: root.id, name: root.name, revision: root.revision }, path: selected }, callbacks);
  };

  return (
    <>
      <DialogHeader titleId={titleId} title={m.relocateTitle(root.name)} onClose={onCancel} closeDisabled={pending} />
      <DialogBody>
        <FolderBrowser
          id={browserId}
          inline
          onSelect={(path) => {
            if (!pending) setSelected(path);
          }}
        />
        {selected === null ? null : (
          <p className={styles.selected}>
            <span className={styles.label}>{m.newPath}</span>
            <span className={styles.path}>{selected}</span>
          </p>
        )}
        {failed === null ? null : (
          <FailureNotice
            error={failed.error}
            context="write"
            messages={relocateFailureMessages}
            title={failed.uncertain ? m.outcomeUnknown : m.actionFailed}
            action={failed.uncertain ? <Button onClick={() => commands.retry(callbacks)}>{m.retry}</Button> : undefined}
          />
        )}
      </DialogBody>
      <DialogFooter>
        <Button disabled={pending} onClick={onCancel}>
          {m.cancel}
        </Button>
        <Button variant="primary" busy={pending} disabled={selected === null} onClick={submit}>
          {m.ok}
        </Button>
      </DialogFooter>
    </>
  );
}
