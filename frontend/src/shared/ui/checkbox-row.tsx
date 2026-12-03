import type { ComponentPropsWithRef, ReactNode } from "react";
import styles from "./checkbox-row.module.css";

type CheckboxRowProps = Omit<ComponentPropsWithRef<"input">, "type" | "className" | "style" | "children"> & {
  children: ReactNode;
  description?: ReactNode;
};

/** 勾选框加文字：label 包住整行，可带一行说明。 */
export function CheckboxRow({ children, description, ...inputProps }: CheckboxRowProps) {
  return (
    <label className={styles.row}>
      <input type="checkbox" {...inputProps} />
      <span>{children}</span>
      {description === undefined ? null : <span className={styles.description}>{description}</span>}
    </label>
  );
}
