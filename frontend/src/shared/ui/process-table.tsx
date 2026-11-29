import type { ReactNode } from "react";
import styles from "./process-table.module.css";

/**
 * 处理表：放在设置卡片里，每行一件可以手动触发的事，四列对齐——图标、名称、现状、操作。
 * 各行可以来自不同的 feature（由路由拼装），列宽由整张表共同决定（行用 subgrid），名称列按最长的名称、操作列靠右。
 * 操作占两列：并排的两个按钮各落一列、同列等宽（用 outline 按钮）；只有一个控件时放在最右一列。
 * 卡片窄于 640px 时现状换到名称下方，两个按钮再下一行平分整宽；只有一个控件时留在名称那一行的行尾。
 */
export function ProcessTable({ label, children }: { label: string; children: ReactNode }) {
  return (
    <ul role="list" aria-label={label} className={styles.table} data-settings-flush="">
      {children}
    </ul>
  );
}

type ProcessRowProps = {
  /** 行首的小图标（装饰）。 */
  icon: ReactNode;
  name: string;
  /** 现状：一句短话或一个控件（例如时间选择）；没有时留空。 */
  status?: ReactNode;
  /** 行尾的操作；没事可做时不给，行里只写现状。 */
  action?: ReactNode;
  /** 这一行操作的结果提示（成功、失败），占名称到操作的整宽，排在行下方。 */
  feedback?: ReactNode;
  /** 行内的对话框（关着时不占位），放进 li 里，列表里只有 li。 */
  children?: ReactNode;
};

export function ProcessRow({ icon, name, status, action, feedback, children }: ProcessRowProps) {
  return (
    <li className={styles.row}>
      <span className={styles.icon} aria-hidden="true">
        {icon}
      </span>
      <span className={styles.name}>{name}</span>
      {present(status) ? <span className={styles.status}>{status}</span> : null}
      {present(action) ? <span className={styles.action}>{action}</span> : null}
      {present(feedback) ? <div className={styles.feedback}>{feedback}</div> : null}
      {children}
    </li>
  );
}

/** 没给（undefined、null、false）的格子不渲染；各格在 CSS 里有固定的列，缺了一格其余的也不挪位。 */
function present(node: ReactNode): boolean {
  return node !== undefined && node !== null && node !== false;
}
