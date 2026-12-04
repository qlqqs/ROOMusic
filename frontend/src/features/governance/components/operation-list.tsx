import { Link } from "@tanstack/react-router";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, StatusTag, VisuallyHidden } from "../../../shared/ui";
import type { OperationItemDTO } from "../api/decoders";
import { changeLines, notRevertibleReason, operationOriginLabel, operationTypeLabel } from "../change-summary";
import styles from "./operation-list.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type OperationListProps = {
  /** 列表的可访问名称。 */
  caption: string;
  items: readonly OperationItemDTO[];
  /** 是否写出对象（专辑或艺人）：某个版本自己的记录里专辑就是这个版本，不重复。 */
  showRelease: boolean;
  /** 点“撤销”：由调用方打开确认对话框，列表不直接发请求。 */
  onRevert: (item: OperationItemDTO) => void;
};

/**
 * 对象：目标是发行的记录，可见的版本链接到它现在所在的专辑（选中这个版本）；目标是专辑的记录（默认版本）链接到专辑本身；
 * 已不可见的只写标题，不给打不开的链接；目标已不存在时说明这一点。
 */
function TargetCell({ item }: { item: OperationItemDTO }) {
  const m = useMessages(governanceMessages);
  const { release, album, artist } = item;
  // 目标是艺人的记录（M5 ⑤）：链接到艺人页（已经合并进别的艺人时，艺人页会带到现在的艺人）；没有可显示的曲目时只写名字。
  if (artist !== null) {
    return artist.visible || artist.redirect_artist_id !== null ? (
      <Link to="/artists/$artistId" params={{ artistId: artist.id }}>
        {artist.name}
      </Link>
    ) : (
      <>{artist.name}</>
    );
  }
  if (release === null && album === null) return <span className={styles.muted}>{m.olAlbumGone}</span>;
  const target = release ?? album;
  if (target === null) return null;
  if (!target.visible) {
    return (
      <>
        {target.title}
        <span className={styles.muted}>{m.hiddenParen}</span>
      </>
    );
  }
  if (release === null) {
    return (
      <Link to="/albums/$groupId" params={{ groupId: target.id }} search={{ release: undefined }}>
        {target.title}
      </Link>
    );
  }
  return (
    <Link to="/albums/$groupId" params={{ groupId: release.group_id }} search={{ release: release.id }}>
      {release.title}
    </Link>
  );
}

/**
 * 操作记录：每条两行。第一行是改动与对象（专辑或艺人），下面是改了什么；第二行是时间、操作者与来源标签（管家、MCP、自动整理）。
 * 可以撤销的右侧有“撤销”，其余在那里写出原因（已撤销、之后又有修改……），不让用户猜。每条的按钮文字相同，时间与类型放进可访问名称，
 * 读屏的按钮列表里能分辨是哪一条。
 */
export function OperationList({ caption, items, showRelease, onRevert }: OperationListProps) {
  const m = useMessages(governanceMessages);
  return (
    <ul className={styles.list} aria-label={caption}>
      {items.map((item) => {
        const origin = operationOriginLabel(item.origin);
        const reason = notRevertibleReason(item);
        const lines = changeLines(item);
        const basis = item.origin?.source === "curation" && item.origin.basis !== undefined && item.origin.basis !== null && item.origin.basis !== "" ? item.origin.basis : null;
        return (
          <li key={item.id} className={styles.item}>
            <p className={styles.what}>
              <span className={styles.type}>{operationTypeLabel(item)}</span>
              {showRelease ? (
                <span className={styles.target}>
                  <TargetCell item={item} />
                </span>
              ) : null}
            </p>
            {lines.length === 0 ? null : (
              <ul className={styles.lines}>
                {lines.map((line, index) => (
                  <li key={index}>{line}</li>
                ))}
              </ul>
            )}
            {basis === null ? null : <p className={styles.basis}>{m.basis(basis)}</p>}
            <p className={styles.meta}>
              <time dateTime={item.created_at}>{formatDateTime(item.created_at)}</time>
              <span className={styles.actor}>{item.actor.username}</span>
              {origin === null ? null : <StatusTag>{origin}</StatusTag>}
            </p>
            <div className={styles.action}>
              {reason !== null ? (
                <span className={styles.reason}>{reason}</span>
              ) : (
                <Button onClick={() => onRevert(item)}>
                  {m.undo}
                  <VisuallyHidden>
                    {m.olUndoHidden(formatDateTime(item.created_at), operationTypeLabel(item))}
                  </VisuallyHidden>
                </Button>
              )}
            </div>
          </li>
        );
      })}
    </ul>
  );
}
