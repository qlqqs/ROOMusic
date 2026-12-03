import { CircleAlert } from "lucide-react";
import type { ReactNode } from "react";
import styles from "./field-error.module.css";

/** 字段级错误行：图标加文字。id 给输入框的 aria-describedby 用；alert 时出现即朗读（提交后才出现的错误）。 */
export function FieldError({ id, alert = false, children }: { id?: string | undefined; alert?: boolean; children: ReactNode }) {
  return (
    <p id={id} className={styles.error} role={alert ? "alert" : undefined}>
      <CircleAlert size={14} aria-hidden="true" />
      <span>{children}</span>
    </p>
  );
}
