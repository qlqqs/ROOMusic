import { Pause, Play } from "lucide-react";
import { Button, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast } from "../../../shared/ui";
import { punct, useMessages } from "../../../shared/i18n";
import type { AnalysisProgressDTO, AudioAnalysisSettingsDTO, AudioAnalysisSettingsPatch } from "../api/decoders";
import { useAnalysisProgress } from "../hooks/use-analysis-progress";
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
 * 设置 › 推荐 最上面的“音频分析”分组（管理员）：
 * 声音分析的开关（部署关闭或组件不可用时停用并说明原因）；开启时一行进度（含估计的剩余时间），行尾是暂停/继续；最后是线程数（也用于响度分析）。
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
          <SettingsGroup title={m.audioAnalysis}>
            <SettingRow label={m.sonicAnalysis} description={description}>
              {({ controlId, descriptionId }) => (
                <Switch
                  id={controlId}
                  aria-describedby={descriptionId}
                  checked={enabled}
                  disabled={!supported || save.isPending}
                  onChange={(next) => save.mutate({ sonic_enabled: next })}
                />
              )}
            </SettingRow>
            {enabled ? <SonicProgressRow paused={shown.sonic_paused} pending={save.isPending} onPause={(paused) => save.mutate({ sonic_paused: paused })} /> : null}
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

/** 声音分析进度：已暂停、进行中（百分比与剩余时间）、等扫描、已完成；没完成时行尾是暂停/继续按钮，完成后不显示。 */
function SonicProgressRow({ paused, pending, onPause }: { paused: boolean; pending: boolean; onPause: (paused: boolean) => void }) {
  const m = useMessages(libraryMessages);
  const progress = useAnalysisProgress();
  /** 估计的剩余时间：不足 1 小时按分钟，不足 48 小时按小时，否则按天；四舍五入，至少为 1。 */
  const remainingText = (seconds: number) =>
    seconds < 3600 ? m.aboutMinutes(Math.max(1, Math.round(seconds / 60))) : seconds < 48 * 3600 ? m.aboutHours(Math.max(1, Math.round(seconds / 3600))) : m.aboutDays(Math.max(1, Math.round(seconds / 86400)));
  const sonic: AnalysisProgressDTO["sonic"] | undefined = progress.data?.sonic;
  const finished = sonic !== undefined && sonic.analyzed + sonic.failed >= sonic.total;
  const parts: string[] = [];
  if (sonic !== undefined) {
    // 全部分析完时只写“已完成”，暂停与否没有区别；之后加入新曲目时才回到“已暂停”与继续按钮。
    if (paused && !finished) parts.push(m.paused);
    if (finished) parts.push(m.done);
    else parts.push(m.analyzedOf(sonic.analyzed, sonic.total));
    if (!paused && !finished && sonic.total > 0) parts.push(`${Math.floor((sonic.analyzed / sonic.total) * 100)}%`);
    if (!paused && !finished && sonic.remaining_seconds !== null) parts.push(m.remaining(remainingText(sonic.remaining_seconds)));
    if (!paused && sonic.state === "waiting_for_scan") parts.push(m.continueAfterScan);
    if (sonic.failed > 0) parts.push(m.failedAnalysis(sonic.failed));
  }
  const showButton = sonic !== undefined && !finished;
  return (
    <SettingRow label={m.progress} plainLabel nested>
      <span className={styles.progress}>
        <span className={styles.value}>{parts.join(punct().clause)}</span>
        {showButton ? (
          <Button
            variant="icon"
            icon={paused ? <Play size={16} /> : <Pause size={16} />}
            label={paused ? m.resumeSonic : m.pauseSonic}
            disabled={pending}
            onClick={() => onPause(!paused)}
          />
        ) : null}
      </span>
    </SettingRow>
  );
}
