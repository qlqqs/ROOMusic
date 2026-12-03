import type { CSSProperties, ReactNode, RefObject } from "react";
import { cx } from "../lib/class-names";
import styles from "./anchored-popover.module.css";
import { ModalDialog } from "./modal-dialog";

type AnchoredPopoverProps = {
  /** 触发按钮打开时的位置（getBoundingClientRect）；null 时关闭。 */
  anchor: DOMRect | null;
  /** 卡片里标题元素的 id，作为对话框的可访问名称。 */
  titleId: string;
  onClose: () => void;
  /** 卡片宽度（px）：用于居中与贴边。 */
  width: number;
  /** 窄屏改成底部抽屉（默认）；很小的卡片（音量）不改。 */
  sheet?: boolean;
  initialFocus?: RefObject<HTMLElement | null>;
  /** 卡片的内边距、排版与底色由使用处给。 */
  className?: string | undefined;
  children: ReactNode;
};

/**
 * 按触发按钮定位的浮起卡片：原生模态对话框（焦点约束、Esc 关闭、关闭后焦点回到按钮），点在卡片外即关闭。
 * 外观与定位见 anchored-popover.module.css。
 */
export function AnchoredPopover({ anchor, titleId, onClose, width, sheet = true, initialFocus, className, children }: AnchoredPopoverProps) {
  const position =
    anchor === null
      ? undefined
      : ({ "--anchor-x": `${anchor.left + anchor.width / 2}px`, "--anchor-top": `${anchor.top}px`, "--anchor-bottom": `${anchor.bottom}px`, "--popover-width": `${width}px` } as CSSProperties);
  const below = anchor !== null && anchor.top < window.innerHeight / 2;
  return (
    <ModalDialog
      open={anchor !== null}
      titleId={titleId}
      onRequestClose={onClose}
      closeOnBackdrop
      {...(initialFocus === undefined ? {} : { initialFocus })}
      className={cx(styles.dialog, sheet && styles.sheet)}
    >
      <div className={cx(styles.card, className)} style={position} data-below={below ? "" : undefined}>
        {children}
      </div>
    </ModalDialog>
  );
}
