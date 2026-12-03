import type { ReactNode } from "react";
import styles from "./status-tag.module.css";

type StatusTagProps = {
  /**
   * 色调只区分层级；状态含义由文字和图标承担，金色不等于成功或风险等级。success 是绿色，用于“推荐”这类肯定的提示；
   * count 是胶囊形的中性数目（“3 处”“12 首”）。警示类标签用 accent，不另设警示色（DESIGN 3.1）。
   */
  tone?: "neutral" | "accent" | "outline" | "success" | "count";
  icon?: ReactNode;
  children: ReactNode;
};

export function StatusTag({ tone = "neutral", icon, children }: StatusTagProps) {
  return (
    <span className={styles.tag} data-tone={tone}>
      {icon === undefined ? null : (
        <span className={styles.icon} aria-hidden="true">
          {icon}
        </span>
      )}
      {children}
    </span>
  );
}
