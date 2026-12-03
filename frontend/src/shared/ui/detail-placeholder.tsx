import type { ReactNode } from "react";
import styles from "./detail-placeholder.module.css";

/** 主从页详情区没有选中项时：居中的淡图标与一句说明（例如“从列表中选择一个发行。”）。 */
export function DetailPlaceholder({ icon, children }: { /** 装饰性的图标（对读屏隐藏）。 */ icon: ReactNode; children: ReactNode }) {
  return (
    <div className={styles.placeholder}>
      <span className={styles.icon} aria-hidden="true">
        {icon}
      </span>
      <p>{children}</p>
    </div>
  );
}
