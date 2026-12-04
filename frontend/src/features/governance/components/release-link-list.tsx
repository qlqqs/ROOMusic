import { Link } from "@tanstack/react-router";
import { Cover } from "../../catalog";
import styles from "./release-link-list.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

export type ReleaseLink = { releaseId: string; groupId: string; title: string; /** 已不可见的发行只写标题，不给链接。 */ visible: boolean };

/** 详情里的“其他版本”：每行一枚缩略图加发行标题的链接，行间细线。接口不带封面，缩略图是统一的唱片占位。 */
export function ReleaseLinkList({ items, label }: { items: readonly ReleaseLink[]; label: string }) {
  const m = useMessages(governanceMessages);
  return (
    <ul className={styles.list} aria-label={label}>
      {items.map((item) => (
        <li key={item.releaseId} className={styles.row}>
          <Cover artwork={null} title={item.title} variant="thumb" size={36} />
          {item.visible ? (
            <Link to="/albums/$groupId" params={{ groupId: item.groupId }} search={{ release: item.releaseId }} className={styles.title}>
              {item.title}
            </Link>
          ) : (
            <span className={styles.title}>
              {item.title} <span className={styles.hidden}>{m.hiddenParen}</span>
            </span>
          )}
        </li>
      ))}
    </ul>
  );
}
