import { useState } from "react";
import { domainOf } from "../tool-labels";
import { safeHref } from "./answer";
import styles from "./thread.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type Source = { title: string; url: string };
type SourceRow = { key: string; href: string | null; text: string; domain: string | null };

/**
 * 外部来源的列表（C8）：标题（空时用域名）与灰色的域名。只有 http、https 的地址是链接，新标签页打开、不带来源页；
 * 其他地址只显示标题，标题也没有时不列。标题与地址来自外部网页，只按文本节点渲染。
 */
export function SourceList({ sources, label, className }: { sources: readonly Source[]; label: string; className?: string | undefined }) {
  const rows = sources.flatMap((source): SourceRow[] => {
    const href = safeHref(source.url);
    const domain = href === null ? null : domainOf(href);
    const title = source.title.trim();
    if (href === null || domain === null) return title === "" ? [] : [{ key: source.url, href: null, text: title, domain: null }];
    return [{ key: source.url, href, text: title === "" ? domain : title, domain: title === "" ? null : domain }];
  });
  if (rows.length === 0) return null;
  return (
    <ol className={className ?? styles.sources} aria-label={label}>
      {rows.map((row, index) => (
        <li key={`${index}:${row.key}`}>
          {row.href === null ? (
            <span className={styles.sourceTitle}>{row.text}</span>
          ) : (
            <a className={styles.sourceTitle} href={row.href} target="_blank" rel="noopener noreferrer">
              {row.text}
            </a>
          )}
          {row.domain === null ? null : <span className={styles.sourceDomain}>{row.domain}</span>}
        </li>
      ))}
    </ol>
  );
}

const CHIP_LIMIT = 3;

/**
 * 回答下面的来源：一行“编号＋域名”的小标签（标题在悬停提示与读屏名里），超过 3 个时末尾“+N”，点开列出全部（标题与域名）。
 * 这一回合回答引用的网页（模型自带搜索给出的引用，已按地址去重）；没有 http、https 地址的只显示编号与标题，不能点。
 */
export function Citations({ citations }: { citations: readonly Source[] }) {
  const m = useMessages(stewardMessages);
  const [expanded, setExpanded] = useState(false);
  const rows = citations.flatMap((citation): { key: string; href: string | null; title: string; domain: string }[] => {
    const href = safeHref(citation.url);
    const domain = href === null ? null : domainOf(href);
    const title = citation.title.trim();
    if (href === null || domain === null) return title === "" ? [] : [{ key: citation.url, href: null, title, domain: title }];
    return [{ key: citation.url, href, title: title === "" ? domain : title, domain }];
  });
  if (rows.length === 0) return null;
  const hidden = rows.length - CHIP_LIMIT;
  return (
    <div className={styles.citations}>
      <ul className={styles.chips} aria-label={m.sources}>
        {rows.slice(0, CHIP_LIMIT).map((row, index) => (
          <li key={`${index}:${row.key}`}>
            {row.href === null ? (
              <span className={styles.chip} title={row.title}>
                <span className={styles.chipIndex}>{index + 1}</span>
                <span className={styles.chipText}>{row.domain}</span>
              </span>
            ) : (
              <a className={styles.chip} href={row.href} target="_blank" rel="noopener noreferrer" title={row.title} aria-label={m.sourceLabel(index + 1, row.title, row.domain)}>
                <span className={styles.chipIndex}>{index + 1}</span>
                <span className={styles.chipText}>{row.domain}</span>
              </a>
            )}
          </li>
        ))}
        {hidden > 0 ? (
          <li>
            <button type="button" className={styles.chip} aria-expanded={expanded} aria-label={expanded ? m.collapseSources : m.moreSources(hidden)} onClick={() => setExpanded((value) => !value)}>
              {expanded ? m.collapse : `+${hidden}`}
            </button>
          </li>
        ) : null}
      </ul>
      {expanded ? <SourceList sources={citations} label={m.allSources} /> : null}
    </div>
  );
}
