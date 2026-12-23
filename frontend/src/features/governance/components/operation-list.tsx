import { Link } from "@tanstack/react-router";
import { CircleHelp, Plug, PencilLine, Sparkles, Undo2, Wand } from "lucide-react";
import { useId, useState } from "react";
import { formatDateTime, formatDayLabel, formatTime } from "../../../shared/lib/time";
import { Button, useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { OperationItemDTO } from "../api/decoders";
import { changeLines, notRevertibleReason, operationOriginLabel, operationTypeLabel } from "../change-summary";
import { foldReverts, groupByDay, type LedgerEntry } from "../operation-ledger";
import styles from "./operation-list.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type OperationListProps = {
  /** 列表的可访问名称。 */
  caption: string;
  items: readonly OperationItemDTO[];
  /** 点“撤销”：由调用方打开确认对话框，列表不直接发请求。 */
  onRevert: (item: OperationItemDTO) => void;
};

/** 改动超过这么多行时先收起，其余的点“还有 N 项”展开。 */
const VISIBLE_CHANGE_LINES = 2;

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

const originIcons = { web: PencilLine, chat: Sparkles, mcp: Plug, curation: Wand, other: CircleHelp } as const;

/** 来源圆标：人工修改、管家、MCP、自动整理与其他五种图标，说法（含外部源与管家的确认方式）在悬停提示与读屏名里。人工修改用金色描边，其余用灰色。 */
function OriginMark({ item }: { item: OperationItemDTO }) {
  const m = useMessages(governanceMessages);
  const source = item.origin?.source ?? "web";
  const label = operationOriginLabel(item.origin) ?? m.olOriginManual;
  const tip = useTooltip(label);
  const Icon = originIcons[source];
  return (
    <span className={styles.mark} data-source={source} data-off={item.reverted_by === null ? undefined : ""} role="img" aria-label={label} {...tip.triggerProps}>
      <Icon size={14} aria-hidden="true" />
      {tip.tooltip}
    </span>
  );
}

/** 改了什么：超过两行时先只显示前两行，“还有 N 项”展开、“收起”收回。 */
function ChangeLines({ item }: { item: OperationItemDTO }) {
  const m = useMessages(governanceMessages);
  const listId = useId();
  const [open, setOpen] = useState(false);
  const lines = changeLines(item);
  if (lines.length === 0) return null;
  const collapsible = lines.length > VISIBLE_CHANGE_LINES;
  const shown = collapsible && !open ? lines.slice(0, VISIBLE_CHANGE_LINES) : lines;
  return (
    <>
      <ul id={listId} className={styles.lines}>
        {shown.map((line, index) => (
          <li key={index}>{line}</li>
        ))}
      </ul>
      {collapsible ? (
        <button type="button" className={styles.more} aria-expanded={open} aria-controls={listId} onClick={() => setOpen(!open)}>
          {open ? m.olFewerChanges : m.olMoreChanges(lines.length - VISIBLE_CHANGE_LINES)}
        </button>
      ) : null}
    </>
  );
}

/**
 * 账簿的一条：左边时间与来源圆标，中间是改动与对象、改了什么、操作者与依据（同一页里撤销了它的记录写在下面），
 * 右边能撤销的放“撤销”，不能撤销的写原因。窄屏时间进操作者那一行，原因也移到那一行，撤销按钮只留图标（读屏名不变）。
 * 时间与原因各写两处，由样式按宽度只显示其中一处（另一处 display: none，读屏也读不到），不会读两遍。
 */
function OperationEntry({ entry, onRevert }: { entry: LedgerEntry; onRevert: (item: OperationItemDTO) => void }) {
  const m = useMessages(governanceMessages);
  const { item, revertedBy } = entry;
  const time = formatTime(item.created_at);
  // 撤销记录已经并在下面时不再写“已撤销”。
  const reason = revertedBy === null ? notRevertibleReason(item) : null;
  const basis = item.origin?.source === "curation" && item.origin.basis !== undefined && item.origin.basis !== null && item.origin.basis !== "" ? item.origin.basis : null;
  return (
    <li className={styles.entry} data-off={item.reverted_by === null ? undefined : ""}>
      <time className={styles.time} dateTime={item.created_at} title={formatDateTime(item.created_at)}>
        {time}
      </time>
      <span className={styles.rail}>
        <OriginMark item={item} />
      </span>
      <div className={styles.body}>
        <p className={styles.what}>
          <span className={styles.type}>{operationTypeLabel(item)}</span>
          <span className={styles.target}>
            <TargetCell item={item} />
          </span>
        </p>
        <ChangeLines item={item} />
        <p className={styles.meta}>
          <span className={styles.narrowTime}>{time}</span>
          <span className={styles.actor}>{item.actor.username}</span>
          {basis === null ? null : <span className={styles.basis}>{m.basis(basis)}</span>}
          {reason === null ? null : (
            <span className={styles.narrowReason}>{reason}</span>
          )}
        </p>
        {revertedBy === null ? null : (
          <p className={styles.revertedBy}>
            <Undo2 size={14} aria-hidden="true" />
            {m.olRevertedBy(formatTime(revertedBy.created_at), revertedBy.actor.username)}
          </p>
        )}
      </div>
      <div className={styles.action}>
        {reason !== null ? (
          <span className={styles.reason}>{reason}</span>
        ) : item.revertible ? (
          <Button size="sm" icon={<Undo2 size={14} />} onClick={() => onRevert(item)}>
            <span className={styles.undoText}>{m.undo}</span>
            <VisuallyHidden>{m.olUndoHidden(formatDateTime(item.created_at), operationTypeLabel(item))}</VisuallyHidden>
          </Button>
        ) : null}
      </div>
    </li>
  );
}

/**
 * 操作记录的账簿：按本地日历日分组（今天、昨天、日期），每组一条细线串起当天的记录；同一页里的撤销记录并进被撤销的那条。
 * 每条的按钮文字相同，时间与类型放进可访问名称，读屏的按钮列表里能分辨是哪一条。
 */
export function OperationList({ caption, items, onRevert }: OperationListProps) {
  const days = groupByDay(foldReverts(items));
  return (
    <div className={styles.ledger} aria-label={caption} role="group">
      {days.map((day) => (
        <section key={day.day} className={styles.day}>
          <h3 className={styles.dayHeading}>
            <span>{formatDayLabel(day.first)}</span>
            {/* 今天、昨天之外的组头已经是日期，不再重复。 */}
            {formatDayLabel(day.first) === day.day ? null : <span className={styles.date}>{day.day}</span>}
          </h3>
          <ul className={styles.entries}>
            {day.entries.map((entry) => (
              <OperationEntry key={entry.item.id} entry={entry} onRevert={onRevert} />
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}
