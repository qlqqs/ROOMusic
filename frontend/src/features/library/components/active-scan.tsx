import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import type { ScanDTO } from "../api/decoders";
import { scanPhase } from "../scan-status";
import styles from "./active-scan.module.css";
import { ScanPhaseTag } from "./scan-phase-tag";
import { ScanProgress } from "./scan-progress";

/**
 * 活动扫描的摘要：状态、进度条（当前阶段与累计文件数）、开始时间与诊断数（诊断数不是进度）。目录名称不在这里显示，
 * 多个目录时只说第几个。管理员可以从这里进入扫描详情；actions 放在状态标签同一行的右端（曲库的扫描行放“停止扫描”）。
 */
export function ActiveScan({ scan, detailLink = false, actions }: { scan: ScanDTO; detailLink?: boolean; actions?: ReactNode }) {
  return (
    <div className={styles.active}>
      <div className={styles.head}>
        <ScanPhaseTag phase={scanPhase(scan)} />
        {actions === undefined ? null : <div className={styles.actions}>{actions}</div>}
      </div>
      <ScanProgress scan={scan} />
      <p className={styles.meta}>
        开始于 {formatDateTime(scan.started_at)}，已发现 {formatCount(scan.diagnostics.total)} 条诊断。
      </p>
      {detailLink ? (
        <p>
          <Link to="/settings/library/scans/$scanId" params={{ scanId: scan.id }}>
            查看扫描详情
          </Link>
        </p>
      ) : null}
    </div>
  );
}
