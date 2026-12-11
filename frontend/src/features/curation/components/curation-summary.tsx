import { Link } from "@tanstack/react-router";
import type { ReactNode } from "react";
import { Wand } from "lucide-react";
import { PendingStatusRow, StatusRow } from "../../../shared/ui";
import { programStateText } from "../curation-text";
import type { CurationProgressDTO } from "../api/decoders";
import { useCurationProgress, useCurationSettings } from "../hooks/use-curation";
import { useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

const icon = <Wand size={16} />;

/**
 * 概览“资料库状态”里的自动整理一行（管理员）：未打开写“未打开”；打开后写状态与“已处理 N / M 个发行”，右侧是百分比；整行链接到设置。
 */
export function CurationSummary() {
  const m = useMessages(curationMessages);
  const settings = useCurationSettings();
  const progress = useCurationProgress(settings.data);
  const link = ({ className, children }: { className: string; children: ReactNode }) => (
    <Link to="/settings/background" className={className}>
      {children}
    </Link>
  );
  if (settings.data === undefined) return <PendingStatusRow icon={icon} label={m.curation} query={settings} />;
  if (!settings.data.enabled) return <StatusRow icon={icon} label={m.curation} value={m.off} renderLink={link} />;
  if (progress.data === undefined) return <PendingStatusRow icon={icon} label={m.curation} query={progress} />;
  const data = progress.data;
  return (
    <StatusRow
      icon={icon}
      label={m.curation}
      detail={m.processedOf(programStateText[data.state], data.releases.processed, data.releases.total)}
      value={`${Math.floor(processedRatio(data) * 100)}%`}
      renderLink={link}
    />
  );
}

/** 已处理的比例：没有发行时为 0。 */
function processedRatio(progress: CurationProgressDTO): number {
  return progress.releases.total === 0 ? 0 : Math.min(1, progress.releases.processed / progress.releases.total);
}
