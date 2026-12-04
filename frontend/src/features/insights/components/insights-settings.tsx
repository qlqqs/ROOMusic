import { QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast } from "../../../shared/ui";
import { formatDateTime } from "../../../shared/lib/time";
import type { InsightsStatusDTO } from "../api/decoders";
import { useInsightsStatus, useSetInsightsEnabled } from "../hooks/use-insights";
import styles from "./insights.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { insightsMessages } from "../messages";

const switchFailures = { get insights_forced_off() { return messagesFor(insightsMessages).forcedOff; } } as const;

/** 上次发送的结果：错误码换成一句话。 */
function lastResult(status: InsightsStatusDTO): string {
  const m = messagesFor(insightsMessages);
  if (status.last_attempt_at === null) return m.notSentYet(formatDateTime(status.first_send_after));
  const when = formatDateTime(status.last_attempt_at);
  if (status.last_error === null) return m.sentOk(when);
  if (status.last_error === "network") return m.networkError(when);
  if (status.last_error === "invalid_response") return m.invalidResponse(when);
  const code = /^http_(\d{3})$/.exec(status.last_error)?.[1];
  return code === undefined ? m.sendFailed(when) : m.httpError(when, code);
}

/** 设置 › 匿名统计（管理员）：开关、上次发送、将要发送的完整内容。 */
export function InsightsSettings() {
  const m = useMessages(insightsMessages);
  const status = useInsightsStatus();
  const update = useSetInsightsEnabled();
  useMutationToast(update, { failure: { title: m.changeFailed, messages: switchFailures } });
  return (
    <QueryContent query={status} loading={<Skeleton label={m.loadingInsights} lines={3} />}>
      {(data) => {
        const enabled = update.isPending ? update.variables : data.enabled;
        return (
          <>
            <SettingsGroup title={m.insights}>
              <SettingRow
                label={m.send}
                description={
                  data.forced_off
                    ? m.disabledByConfig
                    : m.sendDescription(data.endpoint_host)
                }
              >
                {({ controlId, descriptionId }) => (
                  <Switch id={controlId} aria-describedby={descriptionId} checked={!data.forced_off && enabled} disabled={data.forced_off || update.isPending} onChange={(next) => update.mutate(next)} />
                )}
              </SettingRow>
              {data.forced_off || !data.enabled ? null : (
                <SettingRow label={m.lastSent} plainLabel>
                  <span className={styles.value}>{lastResult(data)}</span>
                </SettingRow>
              )}
              <SettingRow label={m.publicSummary} plainLabel>
                <a href={data.public_page_url} target="_blank" rel="noreferrer">
                  {data.public_page_url.replace(/^https?:\/\//, "").replace(/\/$/, "")}
                </a>
              </SettingRow>
            </SettingsGroup>
            <SettingsGroup title={m.payloadTitle}>
              <p className={styles.explain}>
                {m.payloadDescription}
              </p>
              <pre className={styles.payload} aria-label={m.payloadLabel}>{JSON.stringify(data.payload, null, 2)}</pre>
            </SettingsGroup>
          </>
        );
      }}
    </QueryContent>
  );
}
