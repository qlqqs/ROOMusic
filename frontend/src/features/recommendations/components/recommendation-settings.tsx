import { QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast } from "../../../shared/ui";
import { useRecommendationSettings, useSetDailyMixEnabled } from "../hooks/use-recommendation-settings";
import styles from "./recommendation-settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { recommendationMessages } from "../messages";

/**
 * 后台处理 › 每日推荐（管理员）：每日推荐的开关，默认关。开启后马上给最近有收听记录的账号生成今天的推荐；关闭后所有人的每日推荐与对应歌单一起删除。
 * 声音分析没有开启（开关在上方的声音分析分组）或不可用时开关停用，说明换成先开启声音分析。开启时下面列出今天已生成的账号数与更新时间。
 */
export function RecommendationSettings() {
  const m = useMessages(recommendationMessages);
  const settings = useRecommendationSettings();
  const update = useSetDailyMixEnabled();
  useMutationToast(update, { failure: { title: m.changeFailed } });
  return (
    <QueryContent query={settings} loading={<Skeleton label={m.loading} lines={3} />}>
      {(data) => {
        const enabled = update.isPending ? update.variables : data.daily_mix_enabled;
        return (
          <SettingsGroup title={m.dailyMix}>
            <SettingRow label={m.dailyMix} description={data.sonic_available ? m.dailyMixDescription : m.sonicOff}>
              {({ controlId, descriptionId }) => (
                <Switch
                  id={controlId}
                  aria-describedby={descriptionId}
                  checked={data.sonic_available && enabled}
                  disabled={!data.sonic_available || update.isPending}
                  onChange={(next) => update.mutate(next)}
                />
              )}
            </SettingRow>
            {data.sonic_available && data.daily_mix_enabled ? (
              <>
                <SettingRow label={m.generatedToday} plainLabel>
                  <span className={styles.value}>{m.accounts(data.generated_today)}</span>
                </SettingRow>
                <SettingRow label={m.schedule} plainLabel>
                  <span className={styles.value}>{m.scheduleValue(data.timezone)}</span>
                </SettingRow>
              </>
            ) : null}
          </SettingsGroup>
        );
      }}
    </QueryContent>
  );
}
