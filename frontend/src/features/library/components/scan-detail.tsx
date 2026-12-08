import { Link } from "@tanstack/react-router";
import { Ban, FolderSearch } from "lucide-react";
import { useRef, useState } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { isUuid } from "../../../shared/lib/ids";
import { formatDateTime } from "../../../shared/lib/time";
import { BackLink, Button, buttonClassName, Page, QueryContent, Skeleton, StatusPage, ToastButton, useMutationToast } from "../../../shared/ui";
import type { ScanDTO } from "../api/decoders";
import { useCancelScan } from "../hooks/use-scan-commands";
import { useScan } from "../hooks/use-scan";
import { isReportUnavailable, useScanReport } from "../hooks/use-scan-report";
import { isScanFinished, scanPhase } from "../scan-status";
import { scanFailureMessages } from "./root-messages";
import { ScanAddedAlbums } from "./scan-added-albums";
import { ScanDiagnostics } from "./scan-diagnostics";
import { type FlowCounts, ScanFlow } from "./scan-flow";
import { ScanHeaderMeta } from "./scan-header-meta";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

function BackToLibrary() {
  const m = useMessages(libraryMessages);
  return <BackLink label={m.library} accessibleName={m.backToLibrary} renderLink={(props) => <Link to="/settings/library" {...props} />} />;
}

function ScanNotFound() {
  const m = useMessages(libraryMessages);
  return (
    <StatusPage
      icon={<FolderSearch />}
      title={m.scanNotFoundTitle}
      description={m.checkAddress}
      action={<Link to="/settings/library" className={buttonClassName("primary")}>{m.backToLibrary}</Link>}
    />
  );
}

function CancelScan({ scanId }: { scanId: string }) {
  const m = useMessages(libraryMessages);
  const cancel = useCancelScan(scanId);
  const request = () => cancel.mutate();
  useMutationToast(cancel, { failure: { messages: scanFailureMessages, action: <ToastButton onClick={request}>{m.retry}</ToastButton> } });
  return (
    <Button icon={<Ban size={16} />} busy={cancel.isPending} onClick={request}>
      {cancel.isPending ? m.requestingCancel : m.cancelScan}
    </Button>
  );
}

/** 报告只有本功能上线后、已经结束的扫描才有（ready 或 partial）；运行中是 pending，旧扫描与没能生成的是 missing。 */
function hasReport(scan: ScanDTO): boolean {
  return scan.report_status === "ready" || scan.report_status === "partial";
}

/** 三段里曲目与专辑的来源：报告的计数，或者为什么还没有。 */
function flowCountsOf(scan: ScanDTO, report: ReturnType<typeof useScanReport>): FlowCounts {
  if (scan.report_status === "pending" || scan.status === "running") return { kind: "pending" };
  if (!hasReport(scan)) return { kind: "missing" };
  if (report.data !== undefined) return { kind: "report", report: report.data };
  return report.status === "error" && isReportUnavailable(report.error) ? { kind: "missing" } : { kind: "loading" };
}

/**
 * 扫描详情的内容：文件 → 曲目 → 专辑三段（运行中与没有成功结束时下面有进度条），然后是新增的专辑与诊断。
 * 没有成功结束的扫描先看诊断（为什么停下），成功的先看新增了什么。
 */
function ScanBody({ scan, page, onPage }: { scan: ScanDTO; page: number; onPage: (page: number) => void }) {
  const diagnosticsHeading = useRef<HTMLHeadingElement>(null);
  const report = useScanReport(scan.id, page, hasReport(scan));
  // 两段带固定的 key：扫描结束时换顺序只是移动，不会重新挂载（诊断要记得“刚才还在运行”，才会在结束时自动刷新一次）。
  const diagnostics = <ScanDiagnostics key="diagnostics" scanId={scan.id} finished={isScanFinished(scan)} headingRef={diagnosticsHeading} />;
  const albums = hasReport(scan) ? <ScanAddedAlbums key="albums" report={report} page={page} onPage={onPage} /> : null;
  const sections = scanPhase(scan) === "succeeded" ? [albums, diagnostics] : [diagnostics, albums];
  return (
    <>
      <ScanFlow scan={scan} counts={flowCountsOf(scan, report)} onShowDiagnostics={() => diagnosticsHeading.current?.focus()} />
      {sections}
    </>
  );
}

function ScanDetailContent({ scanId }: { scanId: string }) {
  const m = useMessages(libraryMessages);
  const scan = useScan(scanId);
  // 新增专辑的页码放在这里：扫描从运行变成结束时不丢。
  const [page, setPage] = useState(1);
  if (scan.status === "error" && isHttpFailure(failureOf(scan.error), 404)) return <ScanNotFound />;
  const data = scan.data;
  return (
    <Page
      title={data === undefined ? m.scanDetail : m.scanTitle(formatDateTime(data.started_at))}
      back={<BackToLibrary />}
      description={data === undefined ? undefined : <ScanHeaderMeta scan={data} />}
      actions={data !== undefined && scanPhase(data) === "running" ? <CancelScan scanId={data.id} /> : undefined}
    >
      <QueryContent query={scan} loading={<Skeleton label={m.loadingScan} lines={3} />}>
        {(loaded) => <ScanBody key={loaded.id} scan={loaded} page={page} onPage={setPage} />}
      </QueryContent>
    </Page>
  );
}

/** 扫描详情：参数不是 UUID 时不发请求，直接显示“扫描不存在”；服务器返回 404 同样如此。 */
export function ScanDetail({ scanId }: { scanId: string }) {
  return isUuid(scanId) ? <ScanDetailContent scanId={scanId} /> : <ScanNotFound />;
}
