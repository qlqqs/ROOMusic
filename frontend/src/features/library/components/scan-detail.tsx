import { Link } from "@tanstack/react-router";
import { Ban, FolderSearch } from "lucide-react";
import { useRef } from "react";
import { failureOf, isHttpFailure } from "../../../shared/api";
import { isUuid } from "../../../shared/lib/ids";
import { formatDateTime, UNKNOWN_TIME } from "../../../shared/lib/time";
import { formatCount } from "../../../shared/lib/number";
import { BackLink, Button, buttonClassName, FactList, Page, Panel, QueryContent, Skeleton, StatusPage, ToastButton, useMutationToast, type Fact } from "../../../shared/ui";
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

const backToLibrary = <BackLink label="曲库" accessibleName="返回曲库" renderLink={(props) => <Link to="/settings/library" {...props} />} />;

function ScanNotFound() {
  return (
    <StatusPage
      icon={<FolderSearch />}
      title="扫描不存在"
      description="请检查地址是否正确。"
      action={<Link to="/settings/library" className={buttonClassName("primary")}>返回曲库</Link>}
    />
  );
}

function ScanFacts({ scan }: { scan: ScanDTO }) {
  const facts: Fact[] = [
    { label: "开始时间", value: formatDateTime(scan.started_at) },
    { label: "结束时间", value: scan.finished_at === null ? UNKNOWN_TIME : formatDateTime(scan.finished_at) },
    ...(scan.cancel_requested_at === null ? [] : [{ label: "请求取消", value: formatDateTime(scan.cancel_requested_at) }]),
    { label: "诊断", value: `${formatCount(scan.diagnostics.total)} 条` },
  ];
  return <FactList items={facts} />;
}

function CancelScan({ scanId }: { scanId: string }) {
  const cancel = useCancelScan(scanId);
  const request = () => cancel.mutate();
  useMutationToast(cancel, { failure: { messages: scanFailureMessages, action: <ToastButton onClick={request}>重试</ToastButton> } });
  return (
    <div className={styles.cancel}>
      <div>
        <Button icon={<Ban size={16} />} busy={cancel.isPending} onClick={request}>
          {cancel.isPending ? "正在请求取消…" : "取消扫描"}
        </Button>
      </div>
    </div>
  );
}

/** 状态区：成功但跳过了文件时，状态旁的“跳过 N 个文件”把焦点带到下面的诊断。 */
function ScanStatusPanel({ scan, onShowDiagnostics }: { scan: ScanDTO; onShowDiagnostics: () => void }) {
  const phase = scanPhase(scan);
  const skipped = skippedFileCount(scan);
  return (
    <Panel title="状态">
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
  const scan = useScan(scanId);
  const diagnosticsHeading = useRef<HTMLHeadingElement>(null);
  if (scan.status === "error" && isHttpFailure(failureOf(scan.error), 404)) return <ScanNotFound />;
  const finished = scan.data !== undefined && isScanFinished(scan.data);
  return (
    <Page title="扫描详情" back={backToLibrary}>
      <QueryContent query={scan} loading={<Skeleton label="正在加载扫描…" lines={3} />}>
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
