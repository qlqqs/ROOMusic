import { Check } from "lucide-react";
import { useTooltip } from "../../../shared/ui";
import styles from "./fact-tags.module.css";
import { punct } from "../../../shared/i18n";

/** 一个小标签：一项事实一个；tone 为 ok 时前面标勾，warn 时用金色档；tip 写进悬停提示与读屏名。 */
export type FactTag = { key: string; text: string; tone?: "ok" | "warn"; tip?: string };

/** 外部识别里一排小标签：已匹配的发行、冲突在哪、候选的日期地区曲数都用它，写法一致。 */
export function FactTags({ tags }: { tags: readonly FactTag[] }) {
  if (tags.length === 0) return null;
  return (
    <ul className={styles.tags}>
      {tags.map((tag) => (
        <Tag key={tag.key} tag={tag} />
      ))}
    </ul>
  );
}

function Tag({ tag }: { tag: FactTag }) {
  const tip = useTooltip(tag.tip);
  return (
    <li className={styles.tag} data-tone={tag.tone === "warn" ? "accent" : "neutral"} {...tip.triggerProps} tabIndex={tag.tip === undefined ? undefined : 0} aria-label={tag.tip === undefined ? undefined : punct().labelValue(tag.tip, tag.text)}>
      {tag.tone === "ok" ? <Check size={11} aria-hidden="true" /> : null}
      <span aria-hidden={tag.tip === undefined ? undefined : true}>{tag.text}</span>
      {tip.tooltip}
    </li>
  );
}
