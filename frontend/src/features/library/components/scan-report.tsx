import { Link } from "@tanstack/react-router";
import { ArrowRightLeft } from "lucide-react";
import { useId, useRef, useState } from "react";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { Button, type Column, DataTable, FactList, Pagination, Panel, QueryContent, Skeleton, StatusTag } from "../../../shared/ui";
import type { AddedAlbumDTO, ChangeCountsDTO, ScanDTO, ScanReportDTO } from "../api/decoders";
import { isReportUnavailable, useScanReport } from "../hooks/use-scan-report";
import styles from "./scan-report.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

type ChangeRow = { id: string; label: string; counts: ChangeCountsDTO };

const changeColumns: Column<ChangeRow>[] = [
  { id: "kind", get header() { return messagesFor(libraryMessages).category; }, cell: (row) => row.label, rowHeader: true },
  { id: "added", get header() { return messagesFor(libraryMessages).added_; }, cell: (row) => formatCount(row.counts.added), numeric: true },
  { id: "updated", get header() { return messagesFor(libraryMessages).updated; }, cell: (row) => formatCount(row.counts.updated), numeric: true },
  { id: "missing", get header() { return messagesFor(libraryMessages).missing; }, cell: (row) => formatCount(row.counts.missing), numeric: true },
];

function filesText(report: ScanReportDTO): string {
  const m = messagesFor(libraryMessages);
  const { files } = report;
  const processed = m.filesFound(report.status === "ready", files.processed);
  const found = files.changed && files.total !== null ? m.filesFoundCounted(processed, files.total) : processed;
  return files.waiting_for_write ? m.waitingForWrite(found, files.waiting_for_write) : found;
}

function issuesText(report: ScanReportDTO): string {
  const m = messagesFor(libraryMessages);
  const { issues } = report;
  if (issues.may_be_truncated) return m.atLeastIssues(issues.recorded);
  return issues.recorded === 0 ? m.noIssuesShort : m.issueCount(issues.recorded);
}

/** 一张新增的专辑：标题与艺人是扫描时的样子；现在还看得到就链接到它现在所在的专辑，可能接替了旧版本时给出认领入口。 */
function AddedAlbum({ item }: { item: AddedAlbumDTO }) {
  const m = useMessages(libraryMessages);
  const title = item.title_at_scan.trim() === "" ? m.untitled : item.title_at_scan;
  return (
    <li className={styles.album}>
      <span className={styles.albumLine}>
        {item.album !== null && item.current_group_id !== null ? (
          <Link to="/albums/$groupId" params={{ groupId: item.current_group_id }} className={styles.albumTitle}>
            {title}
          </Link>
        ) : (
          <span className={styles.albumTitle}>{title}</span>
        )}
        <span className={styles.artist}>{item.artist_at_scan}</span>
        {item.album === null ? <StatusTag tone="outline">{m.noLongerVisible}</StatusTag> : null}
      </span>
      {item.claim_hints.length === 0 ? null : (
        <ul className={styles.hints} aria-label={m.mayReplace(title)}>
          {item.claim_hints.map((hint) => (
            <li key={hint.id} className={styles.hint}>
              <ArrowRightLeft size={16} aria-hidden="true" className={styles.hintIcon} />
              <span>{m.mayHaveReplaced(hint.title)}</span>
              <Link
                to="/inbox"
                search={{ item: `claim:${hint.id}`, target: item.release_id }}
                className={styles.hintLink}
                aria-label={m.viewAndClaim(hint.title, title)}
              >
                {m.viewAndClaimShort}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </li>
  );
}

function AddedAlbums({ report, isUpdating, onPage }: { report: ScanReportDTO; isUpdating: boolean; onPage: (page: number) => void }) {
  const m = useMessages(libraryMessages);
  const headingId = useId();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const { items, pagination } = report.added_albums;
  // 翻页之后把焦点带到小标题：新的一页从列表开头读起，不停在页底的分页按钮上。
  const goTo = (page: number) => {
    onPage(page);
    headingRef.current?.focus();
  };
  return (
    <section aria-labelledby={headingId} className={styles.added}>
      <h3 id={headingId} ref={headingRef} tabIndex={-1} className={styles.subheading}>
        {m.newAlbums}
      </h3>
      {pagination.total === 0 ? (
        <p>{m.noNewAlbums}</p>
      ) : (
        <>
          <ul className={styles.albums} aria-busy={isUpdating}>
            {items.map((item) => (
              <AddedAlbum key={item.release_id} item={item} />
            ))}
          </ul>
          <Pagination
            label={m.newAlbumsPagination}
            page={pagination.page}
            pageCount={pageCountOf(pagination.total, pagination.page_size)}
            renderLink={(target, props) => (
              <Button onClick={() => goTo(target)}>
                {props.children}
              </Button>
            )}
          />
        </>
      )}
    </section>
  );
}

function ReportBody({ report, isUpdating, onPage }: { report: ScanReportDTO; isUpdating: boolean; onPage: (page: number) => void }) {
  const m = useMessages(libraryMessages);
  const rows: ChangeRow[] = [
    { id: "albums", label: m.albums, counts: report.albums },
    { id: "tracks", label: m.tracks, counts: report.tracks },
  ];
  return (
    <div className={styles.report}>
      {report.status === "partial" ? <p>{m.partialReport}</p> : null}
      <FactList
        items={[
          { label: m.files, value: filesText(report) },
          { label: m.issues, value: issuesText(report) },
        ]}
      />
      <DataTable caption={m.changesCaption} columns={changeColumns} rows={rows} rowKey={(row) => row.id} />
      <AddedAlbums report={report} isUpdating={isUpdating} onPage={onPage} />
    </div>
  );
}

function ScanReportContent({ scanId }: { scanId: string }) {
  const m = useMessages(libraryMessages);
  const [page, setPage] = useState(1);
  const report = useScanReport(scanId, page, true);
  if (report.status === "error" && isReportUnavailable(report.error)) {
    return (
      <Panel title={m.scanReport}>
        <p>{m.reportUnavailable}</p>
      </Panel>
    );
  }
  return (
    <Panel title={m.scanReport}>
      <QueryContent query={report} loading={<Skeleton label={m.loadingReport} lines={4} />}>
        {(data) => <ReportBody report={data} isUpdating={report.isPlaceholderData} onPage={setPage} />}
      </QueryContent>
    </Panel>
  );
}

/**
 * 扫描报告（管理员的扫描详情）：发现的文件、问题条数、专辑与曲目的新增/更新/消失，以及新增专辑的列表。
 * 只有本功能上线后、已经结束的扫描才有：运行中与旧扫描不显示这一块；报告没能生成时只说一句。
 * 没有成功结束的扫描显示停下之前已经保存的那部分变化。
 */
export function ScanReport({ scan }: { scan: ScanDTO }) {
  const m = useMessages(libraryMessages);
  switch (scan.report_status) {
    case undefined:
    case "legacy":
    case "pending":
      return null;
    case "unavailable":
      return (
        <Panel title={m.scanReport}>
          <p>{m.reportUnavailable}</p>
        </Panel>
      );
    case "ready":
    case "partial":
      return <ScanReportContent key={scan.id} scanId={scan.id} />;
  }
}
