import { Link } from "@tanstack/react-router";
import { Users } from "lucide-react";
import { formatCount } from "../../../shared/lib/number";
import { PendingStatusRow, StatusRow } from "../../../shared/ui";
import { summarizeMembers, useMembers } from "../hooks/use-members";
import { useMessages } from "../../../shared/i18n";
import { memberMessages } from "../messages";

const icon = <Users size={16} />;

/** 概览“资料库状态”里的成员一行（管理员）：右侧是启用的成员数，有停用的另写一句；整行进入成员管理。 */
export function MemberSummary() {
  const m = useMessages(memberMessages);
  const members = useMembers();
  if (members.data === undefined) return <PendingStatusRow icon={icon} label={m.members} query={members} />;
  const summary = summarizeMembers(members.data);
  return (
    <StatusRow
      icon={icon}
      label={m.members}
      detail={summary.disabled > 0 ? m.disabledCount(summary.disabled) : undefined}
      value={formatCount(summary.enabled)}
      renderLink={({ className, children }) => (
        <Link to="/settings/members" className={className}>
          {children}
        </Link>
      )}
    />
  );
}
