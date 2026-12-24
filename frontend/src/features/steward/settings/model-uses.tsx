import type { ReactNode } from "react";
import { OptionPicker, SettingRow, SettingsGroup, useMutationToast, useToast } from "../../../shared/ui";
import type { SettingsDTO } from "../api/decoders";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { effectiveModelOf } from "../hooks/use-steward-settings";
import { AgentReasoning } from "./agent-reasoning";
import { settingsFailureMessages } from "./settings-messages";
import { MODEL_PROBE_TOAST, type ModelProbe } from "./use-model-probe";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 模型用途：对话、审查、自动整理（管理员，curation）与共用的思考强度，选中即保存。
 * 换对话模型时顺便检测，检测通过才保存；接口类型是手动选的时只保存、不检测，因为检测会把手动修改清掉。
 */
export function ModelUses({ settings, probe, curation }: { settings: SettingsDTO; probe: ModelProbe; curation: ReactNode }) {
  const m = useMessages(stewardMessages);
  const toast = useToast();
  const chat = useUpdateSettings();
  const review = useUpdateSettings();
  useMutationToast(chat, { success: m.saved, failure: { title: m.saveFailed, messages: settingsFailureMessages } });
  useMutationToast(review, { success: m.saved, failure: { title: m.saveReviewModelFailed, messages: settingsFailureMessages } });
  const probing = useProbePending();
  const model = effectiveModelOf(settings);
  const reviewModel = settings.review_model ?? "";
  const models = settings.probe_result?.models ?? [];
  const options = models.map((item) => ({ value: item.id, hint: item.display_name }));
  const listed = (value: string) => value === "" || models.length === 0 || models.some((item) => item.id === value);
  const switching = probe.pending?.model !== undefined && probe.pending.model !== model ? probe.pending.model : null;
  const pickChat = (next: string) => {
    if (settings.overrides.protocol === undefined && !settings.key_needs_reentry) probe.run({ model: next }, { onSuccess: () => toast.show({ key: MODEL_PROBE_TOAST, tone: "success", message: m.saved }) });
    else {
      probe.clearFailed();
      chat.mutate({ model: next });
    }
  };
  return (
    <SettingsGroup title={m.modelUses}>
      <SettingRow label={m.useChat} description={switching !== null ? m.checkingModel : listed(model) ? undefined : m.modelNotListed} plainLabel>
        {({ descriptionId }) => (
          <OptionPicker
            label={m.chatModel}
            options={options}
            value={model}
            placeholder={m.searchModel}
            busyValue={switching ?? (chat.isPending ? (chat.variables.model ?? null) : null)}
            disabled={probing || review.isPending}
            describedBy={descriptionId}
            onPick={pickChat}
          />
        )}
      </SettingRow>
      <SettingRow label={m.useReview} description={!listed(reviewModel) ? m.modelNotListed : reviewModel === "" || reviewModel === model ? m.reviewSameHint : m.reviewHint} plainLabel>
        {({ descriptionId }) => (
          <OptionPicker
            label={m.reviewModel}
            options={options}
            value={reviewModel}
            emptyLabel={m.sameAsChat}
            placeholder={m.searchModel}
            busyValue={review.isPending ? (review.variables.review_model ?? null) : null}
            disabled={probing || chat.isPending}
            describedBy={descriptionId}
            onPick={(next) => review.mutate({ review_model: next })}
          />
        )}
      </SettingRow>
      {curation}
      <AgentReasoning settings={settings} />
    </SettingsGroup>
  );
}
