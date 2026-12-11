import { Pause, Play } from "lucide-react";
import { Button, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast } from "../../../shared/ui";
import { useMessages } from "../../../shared/i18n";
import type { AudioAnalysisSettingsDTO, AudioAnalysisSettingsPatch } from "../api/decoders";
import { useAudioAnalysisSettings, useSaveAudioAnalysisSettings } from "../hooks/use-audio-analysis-settings";
import { libraryMessages } from "../messages";
import styles from "./audio-analysis-settings.module.css";

const workerChoices = Array.from({ length: 16 }, (_, i) => i + 1);

/** 保存中先按要改的值显示；开启声音分析时服务端会清除暂停，这里同样处理。 */
function applyPatch(settings: AudioAnalysisSettingsDTO, patch: AudioAnalysisSettingsPatch): AudioAnalysisSettingsDTO {
  const next = { ...settings };
  if (patch.sonic_enabled !== undefined) {
    next.sonic_status = patch.sonic_enabled ? "enabled" : "disabled";
    next.sonic_paused = false;
  }
  if (patch.sonic_paused !== undefined) next.sonic_paused = patch.sonic_paused;
  if (patch.workers !== undefined) next.workers = patch.workers;
  return next;
}

/**
 * 后台处理 › “声音分析”分组（管理员）：声音分析的开关（部署关闭或组件不可用时停用并说明原因），开着时开关左侧是暂停/继续，
 * 暂停时前面写“已暂停”；下面是线程数（也用于响度分析）。进度与剩余时间在页面下方的队列表里。
 * 改动即时生效，失败弹出提示并回到服务器上的值。onSonicChanged 在开关变化后调用，由页面让每日推荐的设置重读。
 */
export function AudioAnalysisSettings({ onSonicChanged }: { onSonicChanged?: () => void }) {
  const m = useMessages(libraryMessages);
  const settings = useAudioAnalysisSettings();
  const save = useSaveAudioAnalysisSettings(onSonicChanged);
  useMutationToast(save, { failure: { title: m.analysisSettingsFailed } });
  return (
    <QueryContent query={settings} loading={<Skeleton label={m.loadingAnalysisSettings} lines={3} />}>
      {(data) => {
        const shown = save.isPending ? applyPatch(data, save.variables) : data;
        const supported = shown.sonic_status === "enabled" || shown.sonic_status === "disabled";
        const enabled = shown.sonic_status === "enabled";
        const description =
          shown.sonic_status === "deployment_off" ? m.sonicDeploymentOff : shown.sonic_status === "unavailable" ? m.sonicUnavailable : m.sonicDescription;
        return (
          <SettingsGroup title={m.sonicAnalysis}>
            <SettingRow label={m.sonicAnalysis} description={description}>
              {({ controlId, descriptionId }) => (
                <span className={styles.controls}>
                  {enabled ? (
                    <>
                      {shown.sonic_paused ? <span className={styles.pausedTag}>{m.paused}</span> : null}
                      <Button
                        variant="icon"
                        icon={shown.sonic_paused ? <Play size={16} /> : <Pause size={16} />}
                        label={shown.sonic_paused ? m.resumeSonic : m.pauseSonic}
                        disabled={save.isPending}
                        onClick={() => save.mutate({ sonic_paused: !shown.sonic_paused })}
                      />
                    </>
                  ) : null}
                  <Switch
                    id={controlId}
                    aria-describedby={descriptionId}
                    checked={enabled}
                    disabled={!supported || save.isPending}
                    onChange={(next) => save.mutate({ sonic_enabled: next })}
                  />
                </span>
              )}
            </SettingRow>
            <SettingRow label={m.threads} description={shown.loudness_available ? m.threadsDescription : m.analysisUnavailable}>
              {({ controlId, descriptionId }) => (
                <select
                  id={controlId}
                  className={styles.workers}
                  aria-describedby={descriptionId}
                  value={shown.workers}
                  disabled={!shown.loudness_available}
                  onChange={(event) => save.mutate({ workers: Number(event.target.value) })}
                >
                  {workerChoices.map((count) => (
                    <option key={count} value={count}>
                      {count}
                    </option>
                  ))}
                </select>
              )}
            </SettingRow>
          </SettingsGroup>
        );
      }}
    </QueryContent>
  );
}
