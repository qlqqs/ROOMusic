import type { ComponentPropsWithRef } from "react";
import { cx } from "../lib/class-names";
import styles from "./input.module.css";

type InputProps = Omit<ComponentPropsWithRef<"input">, "className" | "style" | "aria-invalid"> & {
  /** 无效：深色加粗边框；错误文字由调用方用 FieldError 放在旁边并经 aria-describedby 关联。 */
  invalid?: boolean;
  /** 小号（28px），用在行内与密集的编辑里。 */
  compact?: boolean;
};

/** 不带标签的输入框：名称由调用方给（aria-label、外部 label 的 htmlFor）。带标签的字段用 TextField。 */
export function Input({ invalid = false, compact = false, ...rest }: InputProps) {
  return <input {...rest} className={cx(styles.input, compact && styles.compact)} aria-invalid={invalid ? true : undefined} />;
}

/** 让原生 textarea 等控件用同一外观。 */
export function inputClassName({ compact = false, multiline = false }: { compact?: boolean; multiline?: boolean } = {}): string {
  return cx(styles.input, compact && styles.compact, multiline && styles.multiline);
}
