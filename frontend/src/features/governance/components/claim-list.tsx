import { Link } from "@tanstack/react-router";
import { BadgeCheck, Disc3, PencilLine, Star } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { QueueMark, QueueRowContent, queueRowClassName } from "../../../shared/ui";
import type { ClaimEntryDTO } from "../api/decoders";
import { holdsText, locationText } from "../claim-text";
import styles from "./claim-list.module.css";

type ClaimListProps = {
  /** 列表项与是否刚认领完（认领完的留在原处打勾变灰，见 useStickyItems）。 */
  entries: readonly { item: ClaimEntryDTO; done: boolean }[];
  /** 选中的旧版本（地址里的 release）；它的链接带 aria-current。 */
  selectedId: string | undefined;
};

/** 旧版本的文件已经不在：封面位置是虚线框，表达“找不到了”。 */
function GoneCover() {
  return (
    <span className={styles.gone}>
      <Disc3 size={16} strokeWidth={1.5} />
    </span>
  );
}

function HoldMarks({ holds }: { holds: ClaimEntryDTO["holds"] }) {
  return (
    <>
      {holds.corrections.length > 0 ? <QueueMark icon={<PencilLine size={14} />} count={formatCount(holds.corrections.length)} /> : null}
      {holds.reviews.length > 0 ? <QueueMark icon={<BadgeCheck size={14} />} count={formatCount(holds.reviews.length)} /> : null}
      {holds.default ? <QueueMark icon={<Star size={14} />} /> : null}
      {holds.album ? <QueueMark icon={<Disc3 size={14} />} /> : null}
    </>
  );
}

/**
 * 待认领列表：每行一个已不可见的旧版本，是链接（选中写进地址），当前项带 aria-current。
 * 一行是虚线封面、旧版本的标题（有修正时是修正后的名字）、最后一次看到的时间，右侧是留着的修改的图标与数目；
 * 读屏名写全原来的专辑、位置、时间与留着的修改。
 */
export function ClaimList({ entries, selectedId }: ClaimListProps) {
  return (
    <ul className={styles.list}>
      {entries.map(({ item, done }) => {
        const selected = item.release.id === selectedId;
        const seen = `${formatDateTime(item.last_seen_at)} 后不见`;
        const name = [
          item.release.title,
          item.release.edition ?? "",
          item.album === null ? "" : `原来在《${item.album.title}》的专辑里`,
          locationText(item.location),
          `最后一次看到 ${formatDateTime(item.last_seen_at)}`,
          done ? "已认领" : holdsText(item.holds),
        ]
          .filter((part) => part !== "")
          .join("，");
        return (
          <li key={item.release.id}>
            <Link
              to="/claims"
              search={(previous) => ({ ...previous, release: item.release.id, target: undefined })}
              aria-current={selected ? "page" : undefined}
              aria-label={name}
              className={queueRowClassName}
            >
              <QueueRowContent
                cover={<GoneCover />}
                title={item.release.title}
                meta={[item.release.edition ?? "", item.release.artist, seen].filter((part) => part !== "").join(" · ")}
                done={done}
                marks={<HoldMarks holds={item.holds} />}
              />
            </Link>
          </li>
        );
      })}
    </ul>
  );
}
