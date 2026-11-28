import type { ReactNode } from "react";
import { useTooltip } from "./tooltip";
import styles from "./icon-link.module.css";

export type IconLinkProps = { className: string; "aria-label": string; children: ReactNode };

/** 只有图标的链接（打开专辑、去操作记录）：读屏名也是悬停提示；链接由调用方渲染，不依赖路由。 */
export function IconLink({ label, icon, renderLink }: { label: string; icon: ReactNode; renderLink: (props: IconLinkProps) => ReactNode }) {
  const tip = useTooltip(label);
  return (
    <span className={styles.wrap} {...tip.triggerProps}>
      {renderLink({ className: styles.link ?? "", "aria-label": label, children: <span aria-hidden="true" className={styles.icon}>{icon}</span> })}
      {tip.tooltip}
    </span>
  );
}
