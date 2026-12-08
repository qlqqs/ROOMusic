import { RefreshCw } from "lucide-react";
import type { Ref } from "react";
import { formatCount } from "../../../shared/lib/number";
import { Button, Panel, QueryContent, Skeleton } from "../../../shared/ui";
import type { DiagnosticDTO, DiagnosticsPageDTO } from "../api/decoders";
import { diagnosticKindLabel } from "../diagnostic-kinds";
import { useScanDiagnostics } from "../hooks/use-scan-diagnostics";
import styles from "./scan-diagnostics.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

/** 后端最多返回前 100 条明细；总数超过时提示这不是全部。 */
const DETAIL_LIMIT = 100;

type DiagnosticGroup = { kind: string; count: number; items: DiagnosticDTO[] };

/** 按汇总里类别的顺序分组；组头的数目取汇总（明细只有前 100 条，可能比汇总少），没有明细的类别也列出来。 */
function groupDiagnostics(page: DiagnosticsPageDTO): DiagnosticGroup[] {
  const byKind = new Map<string, DiagnosticDTO[]>();
  for (const item of page.items) byKind.set(item.kind, [...(byKind.get(item.kind) ?? []), item]);
  const groups = page.summary.counts.map((entry) => ({ kind: entry.kind, count: entry.count, items: byKind.get(entry.kind) ?? [] }));
  // 汇总里没有、明细里有的类别（汇总与明细不在同一刻读取）排在后面，不丢掉。
  for (const [kind, items] of byKind) if (!groups.some((group) => group.kind === kind)) groups.push({ kind, count: items.length, items });
  return groups;
}

function DiagnosticsBody({ page, finished }: { page: DiagnosticsPageDTO; finished: boolean }) {
  const m = useMessages(libraryMessages);
  if (page.summary.total === 0) {
    return <p className={styles.note}>{finished ? m.noIssuesFinished : m.noIssues}</p>;
  }
  return (
    <>
      <div className={styles.groups}>
        {groupDiagnostics(page).map((group) => (
          <div key={group.kind} className={styles.group}>
            <h3 className={styles.kind}>
              {diagnosticKindLabel(group.kind)}
              <span className={styles.count}>{formatCount(group.count)}</span>
            </h3>
            <ul className={styles.items}>
              {group.items.map((item) => (
                <li key={item.id} className={styles.item}>
                  {/* path 只在后端确认是安全的相对路径时才有。 */}
                  {item.path === null ? <span className={styles.noPath}>{m.noFileForDiagnostic}</span> : <code className={styles.path}>{item.path}</code>}
                  <span className={styles.message}>{item.message}</span>
                </li>
              ))}
            </ul>
          </div>
        ))}
      </div>
      {page.summary.total > page.items.length ? (
        <p className={styles.note}>{m.diagnosticsTruncated(page.summary.total, Math.min(DETAIL_LIMIT, page.items.length))}</p>
      ) : null}
    </>
  );
}

/**
 * 扫描的诊断：按类别分组，每组列出相对路径与说明（最多 100 条明细）。不轮询：运行中可以手动刷新，扫描结束时自动刷新一次。
 * headingRef 让“跳过 N 个”把焦点带到这里。
 */
export function ScanDiagnostics({ scanId, finished, headingRef }: { scanId: string; finished: boolean; headingRef: Ref<HTMLHeadingElement> }) {
  const m = useMessages(libraryMessages);
  const diagnostics = useScanDiagnostics(scanId, finished);
  const total = diagnostics.data?.summary.total;
  return (
    <Panel
      title={m.diagnostics}
      count={total === undefined || total === 0 ? undefined : formatCount(total)}
      headingRef={headingRef}
      action={
        <Button
          variant="icon"
          icon={<RefreshCw size={16} />}
          label={diagnostics.isFetching ? m.refreshing : m.refreshDiagnostics}
          busy={diagnostics.isFetching}
          onClick={() => void diagnostics.refetch()}
        />
      }
    >
      <QueryContent query={diagnostics} loading={<Skeleton label={m.loadingDiagnostics} lines={3} />}>
        {(page) => <DiagnosticsBody page={page} finished={finished} />}
      </QueryContent>
    </Panel>
  );
}
