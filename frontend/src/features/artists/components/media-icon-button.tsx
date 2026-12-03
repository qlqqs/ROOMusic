import type { ReactNode, Ref } from "react";
import { cx } from "../../../shared/lib/class-names";
import { useTooltip } from "../../../shared/ui";
import styles from "./media-icon-button.module.css";

/**
 * 艺人头像与简介上的小图标按钮（28px，触屏 40px）：label 是读屏名，也是悬停提示。
 * danger 悬停变警示色（“图片不对”“简介不对”）；accent 平时就是强调色（保存、联网来源）。
 * disabled 用 aria-disabled，焦点和提示照常，点击被忽略。
 */
export function MediaIconButton({
  label,
  onClick,
  icon,
  tone,
  disabled = false,
  expanded,
  buttonRef,
}: {
  label: string;
  onClick: () => void;
  icon: ReactNode;
  tone?: "danger" | "accent" | undefined;
  disabled?: boolean;
  expanded?: boolean | undefined;
  buttonRef?: Ref<HTMLButtonElement> | undefined;
}) {
  const tip = useTooltip(label);
  return (
    <>
      <button
        ref={buttonRef}
        type="button"
        className={cx(styles.button, tone === "danger" && styles.danger, tone === "accent" && styles.accent)}
        aria-label={label}
        aria-expanded={expanded}
        aria-disabled={disabled ? true : undefined}
        onClick={() => {
          if (!disabled) onClick();
        }}
        {...tip.triggerProps}
      >
        {icon}
      </button>
      {tip.tooltip}
    </>
  );
}
