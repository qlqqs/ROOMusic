import type { ReactNode } from "react";
import { useId, useRef } from "react";
import { Button } from "./button";
import styles from "./confirm-dialog.module.css";
import { DialogBody, DialogFooter, DialogHeader, ModalDialog } from "./modal-dialog";
import { useMessages } from "../i18n";
import { uiMessages } from "./messages";

type ConfirmDialogProps = {
  open: boolean;
  title: string;
  /** 影响范围与后果的说明。 */
  children: ReactNode;
  confirmLabel: string;
  /** 请求进行中：确认按钮忙碌、取消与 Esc 暂时无效，避免关闭一个仍在提交的操作。 */
  pending?: boolean;
  /** 阻塞性错误留在对话框内，不只用短暂提示。 */
  error?: ReactNode;
  /** 确认的前提还没就绪（例如数量还在读取）：确认按钮停用。 */
  confirmDisabled?: boolean;
  /** danger：确认后不能撤销，确认按钮用警示色。 */
  tone?: "default" | "danger";
  onConfirm: () => void;
  onCancel: () => void;
};

/** 破坏性或影响范围较大的操作确认。初始焦点在“取消”上，避免回车直接确认。 */
export function ConfirmDialog({ open, title, children, confirmLabel, pending = false, error, confirmDisabled = false, tone = "default", onConfirm, onCancel }: ConfirmDialogProps) {
  const m = useMessages(uiMessages);
  const titleId = useId();
  const cancelRef = useRef<HTMLButtonElement>(null);

  return (
    <ModalDialog
      open={open}
      titleId={titleId}
      initialFocus={cancelRef}
      size="sm"
      onRequestClose={() => {
        if (!pending) onCancel();
      }}
    >
      <DialogHeader titleId={titleId} title={title} />
      <DialogBody>
        <div className={styles.message}>{children}</div>
        {error}
      </DialogBody>
      <DialogFooter>
        <Button ref={cancelRef} onClick={onCancel} disabled={pending}>
          {m.cancel}
        </Button>
        <Button variant={tone === "danger" ? "danger" : "primary"} busy={pending} disabled={confirmDisabled} onClick={onConfirm}>
          {confirmLabel}
        </Button>
      </DialogFooter>
    </ModalDialog>
  );
}
