import { useId, type ComponentPropsWithRef, type ReactNode } from "react";
import { cx } from "../lib/class-names";
import styles from "./button.module.css";
import { useTooltip } from "./tooltip";

type BaseProps = Omit<ComponentPropsWithRef<"button">, "className" | "style" | "children"> & {
  /**
   * 提交中：不设 disabled，焦点留在按钮上；点击被忽略，读屏得到 aria-busy。
   * 文案由调用方改成“正在…”，让进行中的状态不只靠样式。
   */
  busy?: boolean;
  /** md 为控件高度（桌面 32px）；sm 为 28px，用在密集的工具条与行内图标按钮里，触屏上仍是控件高度。 */
  size?: ButtonSize;
};

export type ButtonVariant = "primary" | "danger" | "secondary" | "outline" | "icon";
export type ButtonSize = "md" | "sm";

/** 让链接也有按钮外观（空状态里的“添加目录”这类导航入口）。导航仍用链接元素，不用 Button。 */
export function buttonClassName(variant: Exclude<ButtonVariant, "icon"> = "secondary", size: ButtonSize = "md"): string {
  return cx(styles.button, styles[variant], size === "sm" && styles.sm);
}

/**
 * 四种外观：
 * - primary：区块里唯一的主要操作，保留描边的按钮外观；
 * - secondary（默认）：其余文字按钮，无边框，悬停或按下才有浅底；
 * - outline：中性细框的文字按钮，用在成排对齐的操作里（全库处理表、暂停与继续），让按钮边界一眼看清；
 * - icon：只有图标，无边框；label 是读屏名，也是悬停提示（tooltip 可以另给提示文字）。
 * 文字按钮也可以给 tooltip：悬停时弹出一行说明按钮做什么，读屏经 aria-describedby 读到同样的话。
 * 给了 tooltip 的文字按钮停用时用 aria-disabled 而不是 disabled（点击被忽略），鼠标移上去仍能看到说明。
 */
type ButtonProps = BaseProps &
  (
    | { variant?: "primary" | "danger" | "secondary" | "outline"; icon?: ReactNode; label?: never; tooltip?: string; children?: ReactNode }
    | { variant: "icon"; icon: ReactNode; label: string; tooltip?: string; children?: never }
  );

/** 命令按钮；导航用链接，不用 Button。type 默认为 "button"，避免在表单里意外提交。 */
export function Button({
  variant = "secondary",
  icon,
  label,
  tooltip,
  busy = false,
  size = "md",
  type = "button",
  onClick,
  onPointerEnter,
  onPointerLeave,
  onPointerDown,
  children,
  disabled,
  "aria-describedby": describedBy,
  ...rest
}: ButtonProps) {
  const describedId = useId();
  const textTip = variant !== "icon" && tooltip !== undefined ? tooltip : undefined;
  const tip = useTooltip(variant === "icon" ? (tooltip ?? label) : textTip);
  // 文字按钮带说明时，停用只是外观与点击上的停用，指针事件照常，悬停能看到说明。
  const soft = textTip !== undefined && disabled === true;
  return (
    <>
      <button
        aria-label={label}
        {...rest}
        aria-describedby={textTip === undefined ? describedBy : [describedBy, describedId].filter(Boolean).join(" ")}
        disabled={soft ? undefined : disabled}
        type={type}
        className={cx(styles.button, styles[variant], size === "sm" && styles.sm)}
        aria-busy={busy ? true : undefined}
        aria-disabled={busy || soft ? true : undefined}
        onPointerEnter={(event) => {
          tip.triggerProps.onPointerEnter(event);
          onPointerEnter?.(event);
        }}
        onPointerLeave={(event) => {
          tip.triggerProps.onPointerLeave();
          onPointerLeave?.(event);
        }}
        onPointerDown={(event) => {
          tip.triggerProps.onPointerDown();
          onPointerDown?.(event);
        }}
        onClick={(event) => {
          if (busy || soft) {
            event.preventDefault();
            return;
          }
          onClick?.(event);
        }}
      >
        {icon === undefined ? null : (
          <span className={styles.glyph} aria-hidden="true">
            {icon}
          </span>
        )}
        {children}
      </button>
      {/* 说明放在按钮外（放里面会并进按钮的名字）；hidden 的元素照样能被 aria-describedby 引用。 */}
      {textTip === undefined ? null : (
        <span id={describedId} hidden>
          {textTip}
        </span>
      )}
      {tip.tooltip}
    </>
  );
}
