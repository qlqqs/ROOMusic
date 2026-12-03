import { FailureNotice, Segmented, SettingRow } from "../../../shared/ui";
import { reasoningEfforts, type ReasoningEffort, type SettingsDTO } from "../api/decoders";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { settingsFailureMessages } from "./settings-messages";

const effortLabels: Record<ReasoningEffort, string> = { low: "低", medium: "中", high: "高" };

/**
 * 思考强度（第六轮）：放在“对话模型”下面，选中即保存（只提交 reasoning_effort）。
 * 管家对话、审查、自动整理与试填都按这一档；检测确认模型不支持这个参数时，后端不传，这里注明已忽略。
 */
export function AgentReasoning({ settings }: { settings: SettingsDTO }) {
  const update = useUpdateSettings();
  // 检测会保存整份设置：检测进行中先不改，免得两次保存交错。
  const probing = useProbePending();
  const current = update.isPending && update.variables.reasoning_effort !== undefined ? update.variables.reasoning_effort : settings.reasoning_effort;
  const ignored = settings.probe_result?.reasoning_effort === "unsupported";
  const description = `强度越高，回答越可靠，但速度更慢、用量更多。管家对话、审查和自动整理都使用此设置。${ignored ? "当前模型不支持，此设置不生效。" : ""}`;
  return (
    <>
      <SettingRow label="思考强度" description={description}>
        {(ids) => (
          <Segmented<ReasoningEffort>
            {...ids}
            options={reasoningEfforts.map((effort) => ({ value: effort, label: effortLabels[effort] }))}
            value={current}
            disabled={update.isPending || probing}
            onChange={(effort) => {
              if (effort !== settings.reasoning_effort) update.mutate({ reasoning_effort: effort });
            }}
          />
        )}
      </SettingRow>
      {update.isError ? <FailureNotice error={update.error} context="write" messages={settingsFailureMessages} title="无法保存思考强度" /> : null}
    </>
  );
}
