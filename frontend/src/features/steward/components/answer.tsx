import { memo } from "react";
import Markdown, { defaultUrlTransform, type Components } from "react-markdown";
import remarkCjkFriendly from "remark-cjk-friendly/parseOnly";
import remarkCjkFriendlyGfmStrikethrough from "remark-cjk-friendly-gfm-strikethrough/parseOnly";
import remarkGfm from "remark-gfm";
import { referenceListOf, referenceOf, referenceRequestOf } from "../references/references";
import { AnswerReferences } from "../references/use-references";
import styles from "./answer.module.css";
import { ReferenceCardList, ReferenceChip } from "./references";
import { messagesFor } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

// 先启用 GFM，再扩展中日韩文本的强调与删除线规则。
const remarkPlugins = [remarkGfm, remarkCjkFriendly, remarkCjkFriendlyGfmStrikethrough];

/** 只有 http、https 的地址渲染成链接；其他协议（javascript:、data: 等）与相对地址只显示文字。 */
export function safeHref(href: string | undefined): string | null {
  if (href === undefined) return null;
  try {
    const url = new URL(href);
    return url.protocol === "http:" || url.protocol === "https:" ? url.href : null;
  } catch {
    return null;
  }
}

/** 站内引用（roomusic:）保留给组件识别；其余地址沿用 react-markdown 的默认清理。 */
function urlTransform(url: string): string {
  return url.startsWith("roomusic:") ? url : defaultUrlTransform(url);
}

// 链接在新标签页打开；站内引用与 MusicBrainz 发行显示为带封面的标签，整段只列引用的列表显示为卡片（对话卡片）；
// 图片不加载，显示替代文字；表格一律左对齐（不用 Markdown 里的对齐标记），外面套一层可横向滚动的容器。
const components: Components = {
  a: ({ href, children }) => {
    const reference = referenceOf(href);
    if (reference !== null) return <ReferenceChip reference={reference}>{children}</ReferenceChip>;
    const target = safeHref(href);
    return target === null ? <span>{children}</span> : (
      <a href={target} target="_blank" rel="noreferrer noopener">
        {children}
      </a>
    );
  },
  ul: ({ node, children }) => {
    const items = referenceListOf(node);
    return items === null ? <ul>{children}</ul> : <ReferenceCardList items={items} ordered={false} />;
  },
  ol: ({ node, children, start }) => {
    const items = referenceListOf(node);
    return items === null ? <ol start={start}>{children}</ol> : <ReferenceCardList items={items} ordered />;
  },
  img: ({ alt }) => <span className={styles.image}>{alt === undefined || alt === "" ? messagesFor(stewardMessages).image : messagesFor(stewardMessages).imageAlt(alt)}</span>,
  table: ({ children }) => (
    <div className={styles.tableWrap}>
      <table>{children}</table>
    </div>
  ),
  th: ({ children }) => <th>{children}</th>,
  td: ({ children }) => <td>{children}</td>,
};

/**
 * 回答的 Markdown（GFM：表格、列表、删除线、任务列表）。不启用原始 HTML：回答里的 HTML 标签按文字显示；
 * 流式过程中正在生成的那段每次增量整段重新解析，其余段落的属性不变就不重绘（memo），已完成的回合不随新事件重新解析。cursor 为真时在末尾显示输入光标。
 * references 是这段回答所在回合的全部文字与是否还在生成，调用方保持引用稳定：有站内引用时，生成完之后一次读取它们，显示成标签与卡片。
 */
export const Answer = memo(function Answer({ text, cursor = false, references }: { text: string; cursor?: boolean; references?: { texts: readonly string[]; live: boolean } }) {
  const content = (
    <div className={styles.answer} data-cursor={cursor ? "" : undefined}>
      <Markdown remarkPlugins={remarkPlugins} components={components} urlTransform={urlTransform}>
        {text}
      </Markdown>
    </div>
  );
  if (references === undefined || referenceRequestOf([text]) === null) return content;
  return (
    <AnswerReferences texts={references.texts} live={references.live}>
      {content}
    </AnswerReferences>
  );
});
