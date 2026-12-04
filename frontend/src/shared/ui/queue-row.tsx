import { Check } from "lucide-react";
import type { ReactNode } from "react";
import styles from "./queue-row.module.css";

/** 队列列表一行的链接样式：列表项本身是链接（选中写进地址），由调用方渲染并带上这个类名。 */
export const queueRowClassName = styles.row ?? "";

type QueueRowContentProps = {
  /** 左侧 40px 的封面或头像。 */
  cover: ReactNode;
  title: string;
  meta: string;
  /** 右侧的问题图标与数目（已处理时换成勾）。 */
  marks?: ReactNode;
  /** 这一项刚处理完：打勾、变灰，留在原处直到离开页面。 */
  done?: boolean;
};

/**
 * 队列（元数据、外部匹配、待认领）列表一行的内容：封面、标题（最多两行）、副标题、右侧标记。
 * 标记只是图标与数目，完整说明由调用方写进链接的读屏名。
 */
export function QueueRowContent({ cover, title, meta, marks, done = false }: QueueRowContentProps) {
  return (
    <span className={styles.content} data-done={done ? "" : undefined}>
      <span className={styles.cover} aria-hidden="true">
        {cover}
      </span>
      <span className={styles.text}>
        <span className={styles.title}>{title}</span>
        {meta === "" ? null : <span className={styles.meta}>{meta}</span>}
      </span>
      <span className={styles.marks} aria-hidden="true">
        {done ? <Check size={16} className={styles.done} /> : marks}
      </span>
    </span>
  );
}

/** 标记里的一项：图标加数目；tone 给需要先看的项上色（外部来源没认出是警示色，分不出版本是强调色）。 */
export function QueueMark({ icon, count, tone }: { icon: ReactNode; count?: string | undefined; tone?: "warning" | "accent" | undefined }) {
  return (
    <span className={styles.mark} data-tone={tone}>
      {icon}
      {count === undefined ? null : <span>{count}</span>}
    </span>
  );
}
