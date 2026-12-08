import type { ReactNode } from "react";
import { formatCount } from "../lib/number";
import styles from "./count-lead.module.css";

/** 确认框的主句：涉及的数量放大写在前面，单位与要做的事接在后面；窄时说明换到下一行。 */
export function CountLead({ count, unit, children }: { count: number; unit: string; children: ReactNode }) {
  return (
    <p className={styles.lead}>
      <span className={styles.figure}>
        <strong>{formatCount(count)}</strong> {unit}
      </span>
      <span>{children}</span>
    </p>
  );
}
