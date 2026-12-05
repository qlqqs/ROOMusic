import { Link, useNavigate } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { pageCountOf } from "../../../shared/lib/pagination";
import { useClampedPage } from "../../../shared/lib/use-clamped-page";
import { formatDateTime, UNKNOWN_TIME } from "../../../shared/lib/time";
import { type Column, DataTable, Pagination, QueryContent, SettingsGroup, Skeleton, VisuallyHidden } from "../../../shared/ui";
import type { ScanDTO } from "../api/decoders";
import { useScanHistory } from "../hooks/use-scan-history";
import { scanPhase, skippedFileCount, skippedFilesText } from "../scan-status";
import { ScanModeTag } from "./scan-mode-tag";
import { ScanPhaseTag } from "./scan-phase-tag";
import { ScanTriggerIcon } from "./scan-trigger-tag";
import styles from "./scan-history-section.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 状态标签，完整重扫另有标签（触发方式在单独一列，只放图标）；成功但跳过了文件时，旁边的“跳过 N 个文件”进入这次扫描的详情看诊断。 */
function ScanStatusCell({ scan }: { scan: ScanDTO }) {
  const m = useMessages(libraryMessages);
  const skipped = skippedFileCount(scan);
  return (
    <span className={styles.status}>
      <ScanPhaseTag phase={scanPhase(scan)} />
      <ScanModeTag mode={scan.mode} />
      {skipped === null ? null : (
        <Link to="/settings/library/scans/$scanId" params={{ scanId: scan.id }}>
          {skippedFilesText(skipped)}
          <VisuallyHidden>{m.scanStartedAt(formatDateTime(scan.started_at))}</VisuallyHidden>
        </Link>
      )}
    </span>
  );
}

const columns: Column<ScanDTO>[] = [
  { id: "started", get header() { return messagesFor(libraryMessages).startTime; }, rowHeader: true, cell: (scan) => formatDateTime(scan.started_at) },
  { id: "status", get header() { return messagesFor(libraryMessages).status; }, cell: (scan) => <ScanStatusCell scan={scan} /> },
  { id: "trigger", get header() { return messagesFor(libraryMessages).trigger; }, cell: (scan) => <ScanTriggerIcon trigger={scan.trigger} /> },
  {
    id: "finished",
    get header() { return messagesFor(libraryMessages).endTime; },
    cell: (scan) => (scan.status === "running" ? messagesFor(libraryMessages).inProgress : scan.finished_at === null ? UNKNOWN_TIME : formatDateTime(scan.finished_at)),
  },
  { id: "diagnostics", get header() { return messagesFor(libraryMessages).diagnosticCountHeader; }, numeric: true, cell: (scan) => formatCount(scan.diagnostics.total) },
  {
    id: "detail",
    get header() { return messagesFor(libraryMessages).detail; },
    hideLabelWhenStacked: true,
    // 每一行的链接文字相同：开始时间放进可访问名称，读屏的链接列表里能分辨是哪一次扫描。
    cell: (scan) => (
      <Link to="/settings/library/scans/$scanId" params={{ scanId: scan.id }} className={styles.detailLink} aria-label={messagesFor(libraryMessages).viewDetailOf(formatDateTime(scan.started_at))}>
        <ChevronRight size={16} aria-hidden="true" />
      </Link>
    ),
  },
];

/**
 * 扫描目录页的“扫描记录”卡片：已结束与进行中的扫描，开始时间最新的在前，每行可进入扫描详情；总次数与分页在卡片下方。
 * 页码来自 URL（scan_page）：页码超出末页时用替换历史的方式改到末页（没有数据时回到第 1 页）。
 * 诊断数是扫描发现的问题数，不是进度。
 */
export function ScanHistorySection({ page }: { page: number }) {
  const m = useMessages(libraryMessages);
  const history = useScanHistory(page);
  const navigate = useNavigate();

  const pagination = history.data?.pagination;
  const outOfRange = useClampedPage({
    page,
    pageCount: pagination === undefined ? 0 : pageCountOf(pagination.total, pagination.page_size),
    ready: pagination !== undefined && !history.isPlaceholderData,
    onOutOfRange: (lastPage) =>
      void navigate({ to: "/settings/library", search: (previous) => ({ ...previous, tab: "records", log: undefined, scan_page: lastPage > 1 ? lastPage : undefined }), replace: true }),
  });

  const data = history.data;
  const listed = data !== undefined && !outOfRange && data.pagination.total > 0;
  return (
    <SettingsGroup
      title={m.scanHistory}
      footer={
        listed ? (
          <div aria-busy={history.isPlaceholderData} className={styles.footer}>
            <p className={styles.note}>{m.scanTotal(data.pagination.total)}</p>
            <Pagination
              label={m.scanHistoryPagination}
              align="end"
              page={data.pagination.page}
              pageCount={pageCountOf(data.pagination.total, data.pagination.page_size)}
              renderLink={(target, props) => (
                <Link activeOptions={{ exact: true }} to="/settings/library" search={(previous) => ({ ...previous, tab: "records", log: undefined, scan_page: target > 1 ? target : undefined })} {...props} />
              )}
            />
          </div>
        ) : null
      }
    >
      <QueryContent query={history} loading={<Skeleton label={m.loadingScanHistory} lines={3} />}>
        {(result) =>
          outOfRange ? (
            <Skeleton label={m.loadingScanHistory} lines={3} />
          ) : result.pagination.total === 0 ? (
            <p>{m.noScanHistory}</p>
          ) : (
            <div aria-busy={history.isPlaceholderData}>
              <DataTable caption={m.scanHistory} columns={columns} rows={result.items} rowKey={(scan) => scan.id} />
            </div>
          )
        }
      </QueryContent>
    </SettingsGroup>
  );
}
