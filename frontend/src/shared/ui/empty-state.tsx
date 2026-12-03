import type { ReactNode } from "react";
import styles from "./empty-state.module.css";

type EmptyStateProps = {
  /** 装饰性的图标（对读屏隐藏）。 */
  icon: ReactNode;
  /** 一句话说明现在是什么情况，例如“还没有歌单”。 */
  title: string;
  /** 下一步怎么做；一句标题已经说清楚时可以省略。 */
  children?: ReactNode;
  /** 下一步的入口（按钮或链接）；没有时不渲染。 */
  action?: ReactNode;
  /** 卡片里的紧凑档：横排，小图标块、标题与说明，入口在右侧（窄屏换到下一行）；自己不画框，放在已有的卡片里。 */
  compact?: boolean;
};

/**
 * 列表为空时的说明：图标、标题、一两句下一步与可选的入口。
 * 整页档居中，虚线框围起来，与“加载中”“失败”区分开；紧凑档用在设置卡片、个人页的区块里。
 */
export function EmptyState({ icon, title, children, action, compact = false }: EmptyStateProps) {
  return (
    <div className={styles.empty} data-compact={compact ? "" : undefined}>
      <span className={styles.icon} aria-hidden="true">
        {icon}
      </span>
      <div className={styles.copy}>
        <p className={styles.title}>{title}</p>
        {children === undefined ? null : <div className={styles.text}>{children}</div>}
      </div>
      {action === undefined ? null : <div className={styles.action}>{action}</div>}
    </div>
  );
}
