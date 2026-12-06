import { ClipboardCopy, Download } from "lucide-react";
import { useCallback } from "react";
import { useMessages } from "../../../shared/i18n";
import { failureToast, type MenuAction, Spinner, useToast } from "../../../shared/ui";
import { fetchCurationReport } from "../api/endpoints";
import { systemMessages } from "../messages";
import { useReportExport } from "./use-report-export";

/**
 * 专辑页“更多操作”里管理员的“复制整理信息”：组内各版本的整理依据与每个文件的原始标签，粘进“整理结果不对”的 issue。
 * 结果弹在顶部；超长或不能复制时下载为文件，提示照实说。
 */
export function useCurationReportAction(groupId: string): MenuAction {
  const m = useMessages(systemMessages);
  const toaster = useToast();
  const fetch = useCallback(() => fetchCurationReport(groupId).then((response) => response.data), [groupId]);
  const report = useReportExport({
    fetch,
    filename: "roomusic-curation",
    onDone: ({ delivery, tooLong }) =>
      toaster.show({ tone: "success", key: "curation-report", message: delivery === "copy" ? m.curationCopied : tooLong ? m.curationTooLong : m.curationDownloaded }),
    onError: (error) => toaster.show(failureToast(error, { title: m.curationFailed, context: "read", key: "curation-report" })),
  });
  return {
    id: "curation-report",
    label: report.pending ? m.curationPending : report.delivery === "copy" ? m.curationCopy : m.curationDownload,
    icon: report.pending ? <Spinner /> : report.delivery === "copy" ? <ClipboardCopy size={16} /> : <Download size={16} />,
    disabled: report.pending,
    onSelect: report.run,
  };
}
