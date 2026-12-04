import { RefreshCw } from "lucide-react";
import type { Ref } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Button, type Column, DataTable, Panel, QueryContent, Skeleton } from "../../../shared/ui";
import type { DiagnosticDTO, DiagnosticsPageDTO } from "../api/decoders";
import { diagnosticKindLabel } from "../diagnostic-kinds";
import { useScanDiagnostics } from "../hooks/use-scan-diagnostics";
import styles from "./scan-diagnostics.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 后端最多返回前 100 条明细；总数超过时提示这不是全部。 */
const DETAIL_LIMIT = 100;

const columns: Column<DiagnosticDTO>[] = [
  { id: "kind", get header() { return messagesFor(libraryMessages).category; }, cell: (item) => diagnosticKindLabel(item.kind) },
  { id: "message", get header() { return messagesFor(libraryMessages).note; }, cell: (item) => item.message },
  // path 只在后端确认是安全的相对路径时才有。
  { id: "path", get header() { return messagesFor(libraryMessages).path; }, cell: (item) => (item.path === null ? "—" : <code>{item.path}</code>) },
];

function DiagnosticsBody({ page, finished }: { page: DiagnosticsPageDTO; finished: boolean }) {
  const m = useMessages(libraryMessages);
  if (page.summary.total === 0) {
    return <p>{finished ? m.noIssuesFinished : m.noIssues}</p>;
  }
  return (
    <>
      <ul className={styles.kinds} aria-label={m.byCategory}>
        {page.summary.counts.map((entry) => (
          <li key={entry.kind} className={styles.kind}>
            <span>{diagnosticKindLabel(entry.kind)}</span>
            <span className={styles.count}>{formatCount(entry.count)}</span>
          </li>
        ))}
      </ul>
      <DataTable caption={m.diagnosticDetails} columns={columns} rows={page.items} rowKey={(item) => item.id} />
      {page.summary.total > page.items.length ? (
        <p className={styles.note}>
          {m.diagnosticsTruncated(page.summary.total, Math.min(DETAIL_LIMIT, page.items.length))}
        </p>
      ) : null}
    </>
  );
}

/**
 * 扫描的诊断：按类别汇总加最多 100 条明细（类别、安全说明、可选的相对路径）。不轮询：
 * 运行中可以手动刷新，扫描结束时自动刷新一次。headingRef 让状态区的“跳过 N 个文件”把焦点带到这里。
 */
export function ScanDiagnostics({ scanId, finished, headingRef }: { scanId: string; finished: boolean; headingRef: Ref<HTMLHeadingElement> }) {
  const m = useMessages(libraryMessages);
  const diagnostics = useScanDiagnostics(scanId, finished);
  return (
    <Panel
      title={m.diagnostics}
      headingRef={headingRef}
      action={
        <Button icon={<RefreshCw size={14} />} busy={diagnostics.isFetching} onClick={() => void diagnostics.refetch()}>
          {diagnostics.isFetching ? m.refreshing : m.refreshDiagnostics}
        </Button>
      }
    >
      <QueryContent query={diagnostics} loading={<Skeleton label={m.loadingDiagnostics} lines={3} />}>
        {(page) => <DiagnosticsBody page={page} finished={finished} />}
      </QueryContent>
    </Panel>
  );
}
