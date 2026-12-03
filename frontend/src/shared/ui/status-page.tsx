import type { ReactNode } from "react";
import { usePageTitle } from "../lib/use-page-title";
import styles from "./status-page.module.css";

type StatusBlockProps = {
  /** 装饰性的图标（对读屏隐藏），放在圆形线框里。 */
  icon: ReactNode;
  /** 页面唯一的 h1。 */
  title: string;
  /** 一句原因。 */
  description: ReactNode;
  /** 回去的入口（链接或按钮）。 */
  action?: ReactNode;
  /** 放在登录卡片里时去掉上下留白、标题小一档。 */
  inCard?: boolean;
};

/** 状态块：圆形线框图标、h1 标题、一句原因与一个入口。页面用 StatusPage；登录卡片（AuthLayout 的 icon）直接用它。 */
export function StatusBlock({ icon, title, description, action, inCard = false }: StatusBlockProps) {
  return (
    <div className={styles.status} data-in-card={inCard ? "" : undefined}>
      <span className={styles.icon} aria-hidden="true">
        {icon}
      </span>
      <h1 className={styles.title}>{title}</h1>
      <div className={styles.description}>{description}</div>
      {action === undefined ? null : <div className={styles.action}>{action}</div>}
    </div>
  );
}

/** 页面不存在、需要管理员权限、对象不存在：在已登录页面的内容区里居中显示状态块，并设置文档标题。 */
export function StatusPage(props: Omit<StatusBlockProps, "inCard">) {
  usePageTitle(props.title);
  return (
    <div className={styles.page}>
      <StatusBlock {...props} />
    </div>
  );
}
