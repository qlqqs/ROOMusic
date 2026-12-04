import { Link } from "@tanstack/react-router";
import { FolderOpen } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { PendingStatusRow, StatusRow } from "../../../shared/ui";
import { summarizeRoots, useRoots } from "../hooks/use-roots";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

const icon = <FolderOpen size={16} />;

/** 概览“资料库状态”里的音乐目录一行（管理员）：右侧是启用的目录数，有停用的另写一句；还没有目录时只写“还没有音乐目录”。整行进入音乐目录。 */
export function RootSummary() {
  const m = useMessages(libraryMessages);
  const roots = useRoots();
  if (roots.data === undefined) return <PendingStatusRow icon={icon} label={m.musicFolders} query={roots} />;
  const summary = summarizeRoots(roots.data);
  const detail = roots.data.length === 0 ? m.noMusicFolders : summary.disabled > 0 ? m.disabledCount(summary.disabled) : undefined;
  return (
    <StatusRow
      icon={icon}
      label={m.musicFolders}
      detail={detail}
      value={roots.data.length === 0 ? undefined : formatCount(summary.active)}
      renderLink={({ className, children }) => (
        <Link to="/settings/library" className={className}>
          {children}
        </Link>
      )}
    />
  );
}
