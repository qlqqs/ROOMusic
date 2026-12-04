import { Link } from "@tanstack/react-router";
import { useViewerScope } from "../../auth";
import { Button, FailureNotice, Notice } from "../../../shared/ui";
import { useAcknowledgeInsightsNotice, useInsightsStatus, useSetInsightsEnabled } from "../hooks/use-insights";
import styles from "./insights.module.css";
import { useMessages } from "../../../shared/i18n";
import { insightsMessages } from "../messages";

/**
 * 概览顶部的说明（管理员）：匿名统计默认开启，管理员确认前一直显示；“知道了”与“关闭统计”都记为已确认（存在服务端，换浏览器也不再出现）。
 * 统计没开（部署配置关闭或已在设置里关掉）时不显示。
 */
export function InsightsNotice() {
  const { viewer } = useViewerScope();
  return viewer.role === "admin" ? <AdminInsightsNotice /> : null;
}

function AdminInsightsNotice() {
  const m = useMessages(insightsMessages);
  const status = useInsightsStatus();
  const acknowledge = useAcknowledgeInsightsNotice();
  const disable = useSetInsightsEnabled();
  const data = status.data;
  if (data === undefined || data.notice_acknowledged || data.forced_off || !data.enabled) return null;
  const pending = acknowledge.isPending || disable.isPending;
  const error = acknowledge.error ?? disable.error;
  return (
    <Notice
      tone="info"
      title={m.insights}
      action={
        <span className={styles.actions}>
          <Link to="/settings/insights">{m.viewPayload}</Link>
          <Button disabled={pending} onClick={() => disable.mutate(false, { onSuccess: () => acknowledge.mutate() })}>
            {m.disable}
          </Button>
          <Button variant="primary" disabled={pending} onClick={() => acknowledge.mutate()}>
            {m.gotIt}
          </Button>
        </span>
      }
    >
      <p className={styles.noticeText}>
        {m.noticeBody}
      </p>
      {error === null ? null : <FailureNotice error={error} context="write" title={m.saveFailed} />}
    </Notice>
  );
}
