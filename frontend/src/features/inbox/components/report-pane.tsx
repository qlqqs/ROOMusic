import { Link } from "@tanstack/react-router";
import { MessageSquare } from "lucide-react";
import { formatDateTime } from "../../../shared/lib/time";
import { ReportCard } from "../../steward";
import type { ReportInboxItemDTO } from "../api/decoders";
import { useMessages } from "../../../shared/i18n";
import { inboxMessages } from "../messages";
import styles from "./report-pane.module.css";

/** 后台调查的报告：上方一行是调查时间与“调查过程”（打开调查会话，可以接着问），下面是报告卡片。 */
export function ReportPane({ item, refresh }: { item: ReportInboxItemDTO; refresh: () => void }) {
  const m = useMessages(inboxMessages);
  const conversation = item.report.conversation_id;
  return (
    <div className={styles.pane}>
      <p className={styles.meta}>
        <span>{m.backgroundInvestigation(formatDateTime(item.report.created_at))}</span>
        {conversation === null ? null : (
          <Link to="/steward/$conversationId" params={{ conversationId: conversation }} className={styles.link}>
            <MessageSquare size={14} aria-hidden="true" />
            {m.investigation}
          </Link>
        )}
      </p>
      <ReportCard report={item.report} onChanged={refresh} />
    </div>
  );
}
