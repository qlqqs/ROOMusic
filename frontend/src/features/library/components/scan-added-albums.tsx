import { Link } from "@tanstack/react-router";
import { ArrowRightLeft, EyeOff } from "lucide-react";
import { useRef, useState } from "react";
import type { UseQueryResult } from "@tanstack/react-query";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { Button, IconLink, Pagination, Panel, QueryContent, Skeleton, StatusTag } from "../../../shared/ui";
import { albumMeta, Cover } from "../../catalog";
import type { AddedAlbumDTO, ScanReportDTO } from "../api/decoders";
import { isReportUnavailable } from "../hooks/use-scan-report";
import styles from "./scan-added-albums.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 收起时显示的条数：多于这么多张才有“展开全部”。 */
const COLLAPSED_COUNT = 5;

/**
 * 一张新增的专辑，两行：40px 封面、标题，下一行是艺人和年份、碟数、曲目数。标题与艺人是扫描时的样子；现在还看得到就链接到
 * 它现在所在的专辑，并用现在的封面与概况；已不可见时封面是占位、整行变灰并带“已不可见”。可能接替了已不可见的旧版本时，
 * 行尾每个旧版本一个“认领”图标链接，接替了哪张写在悬停提示与读屏名里。
 */
function AddedAlbum({ item }: { item: AddedAlbumDTO }) {
  const m = useMessages(libraryMessages);
  const title = item.title_at_scan.trim() === "" ? m.untitled : item.title_at_scan;
  const release = item.album?.representative ?? null;
  return (
    <li className={styles.album} data-hidden={item.album === null || undefined}>
      <span className={styles.cover}>
        <Cover variant="thumb" size={40} artwork={release?.artwork ?? null} title={title} />
      </span>
      <span className={styles.text}>
        {item.album !== null && item.current_group_id !== null ? (
          <Link to="/albums/$groupId" params={{ groupId: item.current_group_id }} className={styles.title}>
            {title}
          </Link>
        ) : (
          <span className={styles.title}>{title}</span>
        )}
        <span className={styles.sub}>
          <span className={styles.artist}>{item.artist_at_scan}</span>
          {release === null ? null : <span>{` · ${albumMeta(release)}`}</span>}
        </span>
      </span>
      {item.album === null ? (
        <span className={styles.flags}>
          <StatusTag tone="outline" icon={<EyeOff size={14} />}>
            {m.noLongerVisible}
          </StatusTag>
        </span>
      ) : null}
      {item.claim_hints.length === 0 ? null : (
        <span className={styles.hints}>
          {item.claim_hints.map((hint) => (
            <IconLink
              key={hint.id}
              label={m.viewAndClaim(hint.title, title)}
              icon={<ArrowRightLeft size={16} />}
              renderLink={(props) => <Link to="/inbox" search={{ item: `claim:${hint.id}`, target: item.release_id }} {...props} />}
            />
          ))}
        </span>
      )}
    </li>
  );
}

function AddedAlbumList({ report, isUpdating, page, onPage }: { report: ScanReportDTO; isUpdating: boolean; page: number; onPage: (page: number) => void }) {
  const m = useMessages(libraryMessages);
  const headingRef = useRef<HTMLHeadingElement>(null);
  // 已经翻过页说明是展开着的（刷新后的第 2 页也直接展开）。
  const [expanded, setExpanded] = useState(page > 1);
  const { items, pagination } = report.added_albums;
  const collapsible = pagination.total > COLLAPSED_COUNT;
  const shown = collapsible && !expanded ? items.slice(0, COLLAPSED_COUNT) : items;
  const pageCount = pageCountOf(pagination.total, pagination.page_size);
  // 翻页与收起之后把焦点带到小标题：新的内容从列表开头读起，不停在页底的按钮上。
  const goTo = (target: number) => {
    onPage(target);
    headingRef.current?.focus();
  };
  const collapse = () => {
    setExpanded(false);
    goTo(1);
  };
  return (
    <Panel title={m.newAlbums} count={pagination.total === 0 ? undefined : formatCount(pagination.total)} headingRef={headingRef}>
      {pagination.total === 0 ? (
        <p className={styles.empty}>{m.noNewAlbums}</p>
      ) : (
        <>
          <ul className={styles.list} aria-busy={isUpdating}>
            {shown.map((item) => (
              <AddedAlbum key={item.release_id} item={item} />
            ))}
          </ul>
          {collapsible ? (
            <div className={styles.footer}>
              {expanded ? <Button onClick={collapse}>{m.showFewerAlbums}</Button> : <Button onClick={() => setExpanded(true)}>{m.showAllAlbums(pagination.total)}</Button>}
              {expanded && pageCount > 1 ? <Pagination label={m.newAlbumsPagination} align="end" page={pagination.page} pageCount={pageCount} onPageChange={goTo} /> : null}
            </div>
          ) : null}
        </>
      )}
    </Panel>
  );
}

/**
 * 扫描详情里的新增专辑（管理员）：小封面两行的列表，标题、艺人与概况、已不可见标签与认领入口。多于 5 张时先只显示 5 张，展开后是整页加分页。
 * 报告没能生成时只说一句；其他加载失败由 QueryContent 给出重试。
 */
export function ScanAddedAlbums({ report, page, onPage }: { report: UseQueryResult<ScanReportDTO>; page: number; onPage: (page: number) => void }) {
  const m = useMessages(libraryMessages);
  if (report.status === "error" && isReportUnavailable(report.error)) {
    return (
      <Panel title={m.newAlbums}>
        <p className={styles.empty}>{m.reportUnavailable}</p>
      </Panel>
    );
  }
  return (
    <QueryContent query={report} loading={<Panel title={m.newAlbums}><Skeleton label={m.loadingReport} lines={3} /></Panel>}>
      {(data) => <AddedAlbumList report={data} isUpdating={report.isPlaceholderData} page={page} onPage={onPage} />}
    </QueryContent>
  );
}
