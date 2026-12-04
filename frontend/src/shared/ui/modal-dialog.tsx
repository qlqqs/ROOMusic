import { X } from "lucide-react";
import type { ReactNode, Ref, RefObject } from "react";
import { useEffect, useRef } from "react";
import { cx } from "../lib/class-names";
import { Button } from "./button";
import styles from "./modal-dialog.module.css";
import { useMessages } from "../i18n";
import { uiMessages } from "./messages";

/** 宽度四档：确认与简单表单 440px，一般表单 520px，带列表或封面的表单 640px，并排对比 980px；窄屏时两侧各留 16px。 */
export type DialogSize = "sm" | "md" | "lg" | "xl";

type ModalDialogProps = {
  open: boolean;
  /** 对话框内标题元素的 id，作为对话框的可访问名称。 */
  titleId: string;
  /** 用户按 Esc 时调用；是否真的关闭由调用方决定（例如提交中忽略）。 */
  onRequestClose: () => void;
  /** 打开后获得焦点的元素；缺省时由浏览器聚焦第一个可聚焦元素。 */
  initialFocus?: RefObject<HTMLElement | null>;
  /** 点对话框外面（遮罩）也调用 onRequestClose。内容要包一层占满对话框的容器，点在内容空白处才不会被当成点外面。 */
  closeOnBackdrop?: boolean;
  /** 宽度档；不给时宽度由内容或 className 决定（抽屉、整屏弹层）。 */
  size?: DialogSize;
  className?: string | undefined;
  /** 固定配色（全屏播放器是深色）：写成对话框的 data-theme，里面与渲染到对话框里的提示、菜单都用这套颜色变量。 */
  theme?: "dark";
  children: ReactNode;
};

/**
 * 原生 <dialog> 模态：打开时焦点进入并被约束在其中，关闭后焦点回到打开前的元素，不只靠点遮罩关闭。
 * 子内容只在打开时渲染，关闭即丢弃其中的私有状态。
 */
export function ModalDialog({ open, titleId, onRequestClose, initialFocus, closeOnBackdrop = false, size, className, theme, children }: ModalDialogProps) {
  const dialogRef = useRef<HTMLDialogElement>(null);

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!open || dialog === null) return;
    const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    if (!dialog.open) dialog.showModal();
    initialFocus?.current?.focus();
    return () => {
      dialog.close();
      if (opener?.isConnected) opener.focus();
    };
  }, [open, initialFocus]);

  return (
    <dialog
      ref={dialogRef}
      className={cx(styles.dialog, size === undefined ? undefined : styles[size], className)}
      data-theme={theme}
      aria-labelledby={titleId}
      onCancel={(event) => {
        // React 让 cancel 沿组件树冒泡：嵌套在另一个对话框里时，Esc 只关闭最上层的这一个。
        if (event.target !== event.currentTarget) return;
        event.preventDefault();
        onRequestClose();
      }}
      onClick={(event) => {
        // 点击遮罩时事件目标是 <dialog> 本身；嵌套的对话框冒泡上来的点击目标不是自己，不处理。
        if (closeOnBackdrop && event.target === event.currentTarget) onRequestClose();
      }}
      onClose={() => {
        // 浏览器自行关闭了对话框（例如连续按 Esc），而调用方仍要求打开：重新打开，由调用方决定何时关闭。
        const dialog = dialogRef.current;
        if (open && dialog !== null && !dialog.open) dialog.showModal();
      }}
    >
      {open ? children : null}
    </dialog>
  );
}

type DialogHeaderProps = {
  /** 标题元素的 id，与 ModalDialog 的 titleId 相同。 */
  titleId: string;
  title: ReactNode;
  /** 标题下一行说明（影响范围、来源）。 */
  description?: ReactNode;
  /** 关闭按钮左边的图标按钮（编辑器的工具）。 */
  actions?: ReactNode;
  /** 给了就在右上角放关闭按钮（读屏名“关闭”）；确认框不给，只留“取消”。 */
  onClose?: () => void;
  /** 提交中等不能关闭的时候。 */
  closeDisabled?: boolean;
  /** 标题可被程序聚焦（打开时把焦点放在标题上，不进入 Tab 顺序）。 */
  headingRef?: Ref<HTMLHeadingElement>;
  /** 内容很长、在对话框里滚动时，标题区固定在顶部（下沿一道细线），关闭按钮始终可见。 */
  sticky?: boolean;
};

/** 对话框标题区：标题、可选说明与右上角的关闭按钮。 */
export function DialogHeader({ titleId, title, description, actions, onClose, closeDisabled = false, headingRef, sticky = false }: DialogHeaderProps) {
  const m = useMessages(uiMessages);
  return (
    <div className={styles.header} data-sticky={sticky ? "" : undefined}>
      <h2 id={titleId} ref={headingRef} tabIndex={headingRef === undefined ? undefined : -1} className={styles.title}>
        {title}
      </h2>
      {description === undefined ? null : <div className={styles.description}>{description}</div>}
      {onClose === undefined && actions === undefined ? null : (
        <span className={styles.tools}>
          {actions}
          {onClose === undefined ? null : <Button variant="icon" icon={<X size={18} />} label={m.close} disabled={closeDisabled} onClick={onClose} />}
        </span>
      )}
    </div>
  );
}

/** 对话框正文：对话框超高时随对话框滚动，按钮栏吸底。 */
export function DialogBody({ children }: { children: ReactNode }) {
  return <div className={styles.body}>{children}</div>;
}

type DialogFooterProps = {
  /** 按钮栏左侧的状态文字（“已修改 2 项”）。 */
  status?: ReactNode;
  /** 按钮上方占满一行的说明、预览与失败提示（随按钮一起吸底）。 */
  notes?: ReactNode;
  /** 正文很长、会滚动的对话框：按钮栏上方加一道细线，与滚上去的正文分开。 */
  divided?: boolean;
  /** 按钮，从左到右是次要到主要。 */
  children: ReactNode;
};

/** 对话框按钮栏：按钮靠右，吸在对话框底部。 */
export function DialogFooter({ status, notes, divided = false, children }: DialogFooterProps) {
  return (
    <div className={styles.footer} data-divided={divided ? "" : undefined}>
      {notes === undefined ? null : <div className={styles.notes}>{notes}</div>}
      {status === undefined ? null : <div className={styles.status}>{status}</div>}
      <div className={styles.actions}>{children}</div>
    </div>
  );
}
