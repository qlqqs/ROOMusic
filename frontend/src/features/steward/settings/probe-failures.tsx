import { Button, useMutationToast } from "../../../shared/ui";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { failureKindLabel, probeStepLabels, protocolLabels, settingsFailureMessages } from "./settings-messages";
import styles from "./settings.module.css";
import type { FailedProbe } from "./use-model-probe";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** 检测没有通过的步骤与原因。 */
export function FailureList({ failures }: { failures: FailedProbe["failures"] }) {
  const m = useMessages(stewardMessages);
  if (failures.length === 0) return null;
  return (
    <ul className={styles.failures} aria-label={m.failedSteps}>
      {failures.map((failure, index) => (
        <li key={index}>
          {probeStepLabels[failure.step]}
          {failure.protocol === undefined ? "" : m.protocolParen(protocolLabels[failure.protocol])}
          {m.failureKindSuffix(failureKindLabel(failure.error.kind))}
          {failure.error.status_code === undefined ? "" : m.statusSuffix(failure.error.status_code)}
          {failure.error.message === "" ? "" : m.failureKindSuffix(failure.error.message)}
        </li>
      ))}
    </ul>
  );
}

/**
 * 这次没有通过的检测（没有保存，原设置不变）。只是换对话模型时没通过的，可以不经检测直接保存这个模型
 * （例如服务商临时限流，或检测方式不适用于这个服务）；保存后由 onSaved 收起。
 */
export function ProbeFailures({ failed, onSaved }: { failed: FailedProbe; onSaved?: () => void }) {
  const m = useMessages(stewardMessages);
  const update = useUpdateSettings();
  const probing = useProbePending();
  useMutationToast(update, { failure: { title: m.saveFailed, messages: settingsFailureMessages } });
  const model = failed.input.endpoint === undefined ? failed.input.model : undefined;
  const savable = onSaved !== undefined && model !== undefined;
  if (failed.failures.length === 0 && !savable) return null;
  return (
    <section className={styles.failed} aria-label={m.probeUnsaved}>
      <p>{model === undefined ? m.probeUnsaved : m.modelCheckFailed(model)}</p>
      <FailureList failures={failed.failures} />
      {savable ? (
        <div>
          <Button variant="outline" busy={update.isPending} disabled={probing} onClick={() => update.mutate({ model }, { onSuccess: onSaved })}>
            {m.useAnyway}
          </Button>
        </div>
      ) : null}
    </section>
  );
}
