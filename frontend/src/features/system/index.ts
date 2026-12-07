// system 的公开入口：“设置 › 备份”页的三个区段，运行版本、新版本检查与诊断信息（设置 › 关于），以及专辑页的“复制整理信息”。
export { BackupFilesSection } from "./components/backup-files-section";
export { BackupRetentionSection } from "./components/backup-retention-section";
export { BackupStatusSection } from "./components/backup-status-section";
export { useBuildInfo } from "./hooks/use-build-info";
export { useSetUpdateCheck, useUpdateCheck } from "./hooks/use-update-check";
export type { UpdateCheckDTO } from "./api/decoders";
export { useDiagnosticsExport, type DiagnosticsExport } from "./hooks/use-report-export";
export { useCurationReportAction } from "./hooks/use-curation-report-action";
