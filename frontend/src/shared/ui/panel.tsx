import type { ReactNode, Ref } from "react";
import { useId } from "react";
import styles from "./panel.module.css";

type PanelProps = {
  title: string;
  /** 紧跟标题的数目（已格式化），次要色小字，例如“新增的专辑 7”。 */
  count?: string | undefined;
  /** 标题右侧的操作，例如跳转链接。 */
  action?: ReactNode;
  /**
   * 标题元素的引用。给了它，标题就可以被程序聚焦（tabIndex=-1，不进入 Tab 顺序）：
   * 翻页之类的操作用它把读屏与键盘焦点带到这个区块的顶部。
   */
  headingRef?: Ref<HTMLHeadingElement>;
  /** 区块的锚点（页内链接跳到这里）。 */
  id?: string | undefined;
  children: ReactNode;
};

/** 页面里的一个区块：细线分隔、h2 标题，不做装饰性卡片。 */
export function Panel({ title, count, action, headingRef, id, children }: PanelProps) {
  const headingId = useId();
  return (
    <section id={id} className={styles.panel} aria-labelledby={headingId} data-panel="">
      <div className={styles.header}>
        <h2 id={headingId} ref={headingRef} tabIndex={headingRef === undefined ? undefined : -1}>
          {title}
          {count === undefined ? null : <span className={styles.count}>{count}</span>}
        </h2>
        {action === undefined ? null : <div className={styles.action}>{action}</div>}
      </div>
      <div className={styles.body}>{children}</div>
    </section>
  );
}
