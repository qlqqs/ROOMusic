import { ChevronLeft } from "lucide-react";
import type { ReactNode } from "react";
import styles from "./back-link.module.css";

export type BackLinkProps = { className: string; "aria-label": string; children: ReactNode };

/** 详情页标题上方的“‹ 上级”。链接由调用方渲染（路由在 feature 里），把 props 原样传给链接。 */
export function BackLink({ label, accessibleName, renderLink }: { label: string; accessibleName: string; renderLink: (props: BackLinkProps) => ReactNode }) {
  return renderLink({
    className: styles.back ?? "",
    "aria-label": accessibleName,
    children: (
      <>
        <ChevronLeft size={16} aria-hidden="true" />
        {label}
      </>
    ),
  });
}
