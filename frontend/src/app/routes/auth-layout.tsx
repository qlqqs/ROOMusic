import type { ReactNode } from "react";
import { BrandMark } from "../brand/brand-mark";
import { usePageTitle } from "../../shared/lib/use-page-title";
import { StatusBlock } from "../../shared/ui";
import styles from "./auth-layout.module.css";

type AuthLayoutProps = {
  /** 页面的唯一 h1，同时是文档标题。 */
  title: string;
  description?: ReactNode;
  /** 状态卡片（例如服务不可用）：标题区换成圆形线框图标、标题与原因居中的状态块。 */
  icon?: ReactNode;
  children?: ReactNode;
};

/** 登录、初始化与启动失败共用的居中卡片（不含已登录外壳）。 */
export function AuthLayout({ title, description, icon, children }: AuthLayoutProps) {
  usePageTitle(title);
  return (
    <main className={styles.page}>
      <div className={styles.sheet}>
        <p className={styles.brand}><BrandMark /></p>
        {icon === undefined ? (
          <header className={styles.header}>
            <h1>{title}</h1>
            {description === undefined ? null : <p className={styles.description}>{description}</p>}
          </header>
        ) : (
          <StatusBlock inCard icon={icon} title={title} description={description} action={children} />
        )}
        {icon === undefined ? children : null}
      </div>
    </main>
  );
}
