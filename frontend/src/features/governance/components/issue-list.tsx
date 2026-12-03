import { Link } from "@tanstack/react-router";
import { FileX, Split, Tag } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { QueueMark, QueueRowContent, queueRowClassName } from "../../../shared/ui";
import { albumArtistOf, Cover } from "../../catalog";
import type { IssueCountsDTO, IssueListItemDTO } from "../api/decoders";
import { issueCountsText } from "../issue-text";
import styles from "./issue-list.module.css";

type IssueListProps = {
  /** 列表项与是否刚处理完（处理完的留在原处打勾变灰，见 useStickyItems）。 */
  entries: readonly { item: IssueListItemDTO; done: boolean }[];
  /** 看的是待处理还是已核对：每行的数目取对应的一组。 */
  status: "open" | "reviewed";
  /** 选中的版本（地址里的 release）；它的链接带 aria-current。 */
  selectedId: string | undefined;
};

function IssueMarks({ counts }: { counts: IssueCountsDTO }) {
  return (
    <>
      {counts.fields > 0 ? <QueueMark icon={<Tag size={14} />} count={formatCount(counts.fields)} /> : null}
      {counts.grouping > 0 ? <QueueMark icon={<Split size={14} />} /> : null}
      {counts.missing_tracks > 0 ? <QueueMark icon={<FileX size={14} />} count={formatCount(counts.missing_tracks)} /> : null}
    </>
  );
}

/**
 * 问题列表：每行一个版本，是链接（选中写进地址，前进、后退与分享都成立），当前项带 aria-current。
 * 一行是封面、专辑名、版本说明与艺人，右侧是问题图标与数目；读屏名写全“专辑名，版本说明 · 艺人，2 个字段 · 归组冲突”。
 * 刚处理完的版本打勾变灰，读屏名写“已处理”。
 */
export function IssueList({ entries, status, selectedId }: IssueListProps) {
  return (
    <ul className={styles.list}>
      {entries.map(({ item, done }) => {
        const counts = status === "reviewed" ? item.reviewed : item.open;
        const countText = issueCountsText(counts);
        const meta = [item.edition, albumArtistOf(item.release)].filter((part) => part !== null).join(" · ");
        const selected = item.release.id === selectedId;
        const state = done ? "已处理" : countText === "" ? "没有待处理的问题" : countText;
        return (
          <li key={item.release.id}>
            <Link
              from="/issues"
              to="/issues"
              search={(previous) => ({ ...previous, release: item.release.id })}
              aria-current={selected ? "page" : undefined}
              aria-label={[item.release.title, meta, state].filter((part) => part !== "").join("，")}
              className={queueRowClassName}
            >
              <QueueRowContent
                cover={<Cover artwork={item.release.artwork} title={item.release.title} variant="thumb" size={40} />}
                title={item.release.title}
                meta={meta}
                done={done}
                marks={<IssueMarks counts={counts} />}
              />
            </Link>
          </li>
        );
      })}
    </ul>
  );
}
