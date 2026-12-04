import { Link } from "@tanstack/react-router";
import { Ban, FolderSearch } from "lucide-react";
import { useRef } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { isUuid } from "../../../shared/lib/ids";
import { formatDateTime, UNKNOWN_TIME } from "../../../shared/lib/time";
import { BackLink, Button, buttonClassName, type Fact, FactList, Page, Panel, QueryContent, Skeleton, StatusPage, ToastButton, useMutationToast } from "../../../shared/ui";
import type { ScanDTO } from "../api/decoders";
import { useCancelScan } from "../hooks/use-scan-commands";
import { useScan } from "../hooks/use-scan";
import { isScanFinished, scanPhase, scanPhaseNotes, skippedFileCount, skippedFilesText } from "../scan-status";
import { scanFailureMessages } from "./root-messages";
import styles from "./scan-detail.module.css";
import { ScanDiagnostics } from "./scan-diagnostics";
import { ScanModeTag } from "./scan-mode-tag";
import { ScanPhaseTag } from "./scan-phase-tag";
import { ScanTriggerTag } from "./scan-trigger-tag";
import { ScanProgress } from "./scan-progress";
import { ScanReport } from "./scan-report";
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

function ScanFacts({ scan }: { scan: ScanDTO }) {
  const m = useMessages(libraryMessages);
  const facts: Fact[] = [
    { label: m.startTime, value: formatDateTime(scan.started_at) },
    { label: m.endTime, value: scan.finished_at === null ? UNKNOWN_TIME : formatDateTime(scan.finished_at) },
    ...(scan.cancel_requested_at === null ? [] : [{ label: m.cancelRequested, value: formatDateTime(scan.cancel_requested_at) }]),
    { label: m.diagnostics, value: m.diagnosticCount(scan.diagnostics.total) },
  ];
  return <FactList items={facts} />;
}

function CancelScan({ scanId }: { scanId: string }) {
  const m = useMessages(libraryMessages);
  const cancel = useCancelScan(scanId);
  const request = () => cancel.mutate();
  useMutationToast(cancel, { failure: { messages: scanFailureMessages, action: <ToastButton onClick={request}>{m.retry}</ToastButton> } });
  return (
    <div className={styles.cancel}>
      <div>
        <Button icon={<Ban size={16} />} busy={cancel.isPending} onClick={request}>
          {cancel.isPending ? m.requestingCancel : m.cancelScan}
        </Button>
      </div>
    </div>
  );
}

/** 状态区：成功但跳过了文件时，状态旁的“跳过 N 个文件”把焦点带到下面的诊断。 */
function ScanStatusPanel({ scan, onShowDiagnostics }: { scan: ScanDTO; onShowDiagnostics: () => void }) {
  const m = useMessages(libraryMessages);
  const phase = scanPhase(scan);
  const skipped = skippedFileCount(scan);
  return (
    <Panel title={m.status}>
      <div className={styles.status}>
        {/* 礼貌型 live region：只在阶段变化时播报一次，轮询得到相同的阶段不会重复播报。 */}
        <p role="status">
          <ScanPhaseTag phase={phase} />
        </p>
        <ScanTriggerTag trigger={scan.trigger} />
        <ScanModeTag mode={scan.mode} />
        {skipped === null ? null : <Button onClick={onShowDiagnostics}>{skippedFilesText(skipped)}</Button>}
      </div>
      <ScanProgress scan={scan} showRoot />
      {scanPhaseNotes[phase] === null ? null : <p>{scanPhaseNotes[phase]}</p>}
      <ScanFacts scan={scan} />
      {phase === "running" ? <CancelScan scanId={scan.id} /> : null}
    </Panel>
  );
}

function ScanDetailContent({ scanId }: { scanId: string }) {
  const m = useMessages(libraryMessages);
  const scan = useScan(scanId);
  const diagnosticsHeading = useRef<HTMLHeadingElement>(null);
  if (scan.status === "error" && isHttpFailure(failureOf(scan.error), 404)) return <ScanNotFound />;
  const finished = scan.data !== undefined && isScanFinished(scan.data);
  return (
    <Page title={m.scanDetail} back={<BackToLibrary />}>
      <QueryContent query={scan} loading={<Skeleton label={m.loadingScan} lines={3} />}>
        {(data) => <ScanStatusPanel scan={data} onShowDiagnostics={() => diagnosticsHeading.current?.focus()} />}
      </QueryContent>
      {scan.data === undefined ? null : <ScanReport scan={scan.data} />}
      {scan.data === undefined ? null : <ScanDiagnostics scanId={scanId} finished={finished} headingRef={diagnosticsHeading} />}
    </Page>
  );
}

/** 扫描详情：参数不是 UUID 时不发请求，直接显示“扫描不存在”；服务器返回 404 同样如此。 */
export function ScanDetail({ scanId }: { scanId: string }) {
  return isUuid(scanId) ? <ScanDetailContent scanId={scanId} /> : <ScanNotFound />;
}
