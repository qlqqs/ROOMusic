import { QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast } from "../../../shared/ui";
import { formatDateTime } from "../../../shared/lib/time";
import type { InsightsStatusDTO } from "../api/decoders";
import { useInsightsStatus, useSetInsightsEnabled } from "../hooks/use-insights";
import styles from "./insights.module.css";

const switchFailures = { insights_forced_off: "匿名统计已由部署配置（ROOMUSIC_INSIGHTS_DISABLED）停用，无法在此更改。" } as const;

/** 上次发送的结果：错误码换成一句话。 */
function lastResult(status: InsightsStatusDTO): string {
  if (status.last_attempt_at === null) return `尚未发送。最早将在 ${formatDateTime(status.first_send_after)} 之后首次发送。`;
  const when = formatDateTime(status.last_attempt_at);
  if (status.last_error === null) return `${when} 发送成功。`;
  if (status.last_error === "network") return `${when} 无法连接统计服务，将于明天重试。`;
  if (status.last_error === "invalid_response") return `${when} 统计服务返回的内容无效，将于明天重试。`;
  const code = /^http_(\d{3})$/.exec(status.last_error)?.[1];
  return code === undefined ? `${when} 发送失败，将于明天重试。` : `${when} 统计服务返回 ${code}，将于明天重试。`;
}

/** 设置 › 匿名统计（管理员）：开关、上次发送、将要发送的完整内容。 */
export function InsightsSettings() {
  const status = useInsightsStatus();
  const update = useSetInsightsEnabled();
  useMutationToast(update, { failure: { title: "无法更改设置", messages: switchFailures } });
  return (
    <QueryContent query={status} loading={<Skeleton label="正在加载匿名统计…" lines={3} />}>
      {(data) => {
        const enabled = update.isPending ? update.variables : data.enabled;
        return (
          <>
            <SettingsGroup title="匿名统计">
              <SettingRow
                label="发送匿名统计"
                description={
                  data.forced_off
                    ? "已由部署配置（ROOMUSIC_INSIGHTS_DISABLED）停用，不会发送。"
                    : `每天向 ${data.endpoint_host} 发送一次，帮助项目了解使用中的实例数量和功能启用情况。不包含曲目、文件名、账号、地址或 IP。`
                }
              >
                {({ controlId, descriptionId }) => (
                  <Switch id={controlId} aria-describedby={descriptionId} checked={!data.forced_off && enabled} disabled={data.forced_off || update.isPending} onChange={(next) => update.mutate(next)} />
                )}
              </SettingRow>
              {data.forced_off || !data.enabled ? null : (
                <SettingRow label="上次发送" plainLabel>
                  <span className={styles.value}>{lastResult(data)}</span>
                </SettingRow>
              )}
              <SettingRow label="公开的统计汇总" plainLabel>
                <a href={data.public_page_url} target="_blank" rel="noreferrer">
                  {data.public_page_url.replace(/^https?:\/\//, "").replace(/\/$/, "")}
                </a>
              </SettingRow>
            </SettingsGroup>
            <SettingsGroup title="发送的内容">
              <p className={styles.explain}>
                以下是将要发送的完整内容，与实际发送的内容相同。实例 ID 在首次启动时随机生成；数字均为分档，例如曲目数只发送“1k-10k”这样的范围。
              </p>
              <pre className={styles.payload} aria-label="将要发送的内容">{JSON.stringify(data.payload, null, 2)}</pre>
            </SettingsGroup>
          </>
        );
      }}
    </QueryContent>
  );
}
