import { RefreshCw } from "lucide-react";
import type { RefObject } from "react";
import { Button, SettingsGroup, useMutationToast, useToast } from "../../../shared/ui";
import type { SettingsDTO } from "../api/decoders";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { effectiveModelOf } from "../hooks/use-steward-settings";
import { ProbeFailures } from "./probe-failures";
import { ProbeFacts, ProbeProblems, problemsOf } from "./probe-result";
import { settingsFailureMessages } from "./settings-messages";
import styles from "./settings.module.css";
import { MODEL_PROBE_TOAST, type ModelProbe } from "./use-model-probe";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 连接卡：接口地址、状态与密钥末四位，重新检测与更换；下面依次是需要处理的问题、这次没通过的检测、六格检测结果。
 * 有必须处理的问题时状态写“需要处理”；检测结果失效（改了接口类型或密钥）时写“未检测”。
 */
export function ModelConnection({ settings, probe, replaceButton, onReplace }: { settings: SettingsDTO; probe: ModelProbe; replaceButton: RefObject<HTMLButtonElement | null>; onReplace: () => void }) {
  const m = useMessages(stewardMessages);
  const toast = useToast();
  const probing = useProbePending();
  const update = useUpdateSettings();
  useMutationToast(update, { failure: { title: m.modifyFailed, messages: settingsFailureMessages } });
  const problems = problemsOf(settings);
  const state = problems.some((problem) => problem.blocking) ? "bad" : settings.probe_result === null ? "unknown" : "ok";
  const model = effectiveModelOf(settings);
  const rechecking = probe.pending !== null && probe.pending.model === model;
  return (
    <SettingsGroup title={m.connection}>
      <div className={styles.connection} data-settings-flush="">
        <div className={styles.service}>
          <p className={styles.serviceLine}>
            <span className={styles.endpoint}>{settings.endpoint}</span>
            <span className={styles.state} data-state={state}>
              {state === "bad" ? m.needsAttention : state === "unknown" ? m.notChecked : m.connected}
            </span>
          </p>
          <p className={styles.muted}>{settings.key_saved ? m.keyTail(settings.key_last_four) : m.noKey}</p>
        </div>
        <div className={styles.actions}>
          <Button icon={<RefreshCw size={16} />} busy={rechecking} disabled={update.isPending || (probing && !rechecking) || settings.key_needs_reentry} onClick={() => probe.run({ model }, { onSuccess: () => toast.show({ key: MODEL_PROBE_TOAST, tone: "success", message: m.checkDone }) })}>
            {rechecking ? m.probing : m.recheck}
          </Button>
          <Button ref={replaceButton} variant="outline" disabled={probing || update.isPending} onClick={onReplace}>
            {m.replace}
          </Button>
        </div>
      </div>
      <ProbeProblems problems={problems} />
      {probe.failed === null ? null : <ProbeFailures failed={probe.failed} {...(probe.failed.input.model === model ? {} : { onSaved: probe.clearFailed })} />}
      <ProbeFacts settings={settings} disabled={probing || update.isPending} onModify={(overrides) => update.mutate({ overrides })} />
    </SettingsGroup>
  );
}
