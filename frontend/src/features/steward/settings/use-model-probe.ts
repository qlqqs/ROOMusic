import { useRef, useState } from "react";
import { describeFailure, errorBodyOf, failureOf } from "../../../shared/api";
import { useResultToast } from "../../../shared/ui";
import { decodeProbeFailure, type ProbeResultDTO, type SettingsDTO } from "../api/decoders";
import { useProbeSettings } from "../hooks/use-agent-settings";
import { egressDeniedText, settingsFailureMessages } from "./settings-messages";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** 检测的提示共用一个 key：重试成功后替换掉上一次的失败。 */
export const MODEL_PROBE_TOAST = "model-probe";

export type ProbeInput = { endpoint?: string; model?: string };

/** 没有通过的检测：报告没有存进设置。input 是那次检测提交的内容。 */
export type FailedProbe = { failures: NonNullable<ProbeResultDTO["failures"]>; input: ProbeInput };

function failuresOf(error: unknown): FailedProbe["failures"] {
  try {
    return decodeProbeFailure(errorBodyOf(error)).probe_result.failures ?? [];
  } catch {
    return [];
  }
}

/** 检测失败的说明：接口错误码按合同 4.3 的分类；模型端点的失败用后端按分类给的固定说明。 */
function probeFailureText(error: unknown): string {
  const m = messagesFor(stewardMessages);
  const failure = failureOf(error);
  if (failure === null) return m.probeIncomplete;
  if (failure.kind !== "http") return describeFailure(failure, { context: "write" }).message;
  switch (failure.code) {
    case "egress_denied":
      return egressDeniedText();
    case "provider_timeout":
      return m.probeTimeout;
    case "provider_unreachable":
      return failure.message === "" ? m.probeUnreachable : `${failure.message.replace(/。$/, "")}。`;
    case "steward_not_configured":
      return m.probeNotConfigured;
    default:
      return describeFailure(failure, { context: "write", messages: settingsFailureMessages }).message;
  }
}

function requestIdOf(error: unknown): string | null {
  const failure = failureOf(error);
  return failure === null || failure.kind === "aborted" ? null : failure.requestId;
}

/**
 * 模型页共用的一次检测：连接、选对话模型与重新检测都走它，成功即保存，失败时原设置不变、报告留在 failed 里。
 * 密钥只在提交时放进 ref，由 mutationFn 取用，不进 mutation 的 variables。
 */
export function useModelProbe() {
  const m = useMessages(stewardMessages);
  const secret = useRef<string | null>(null);
  const probe = useProbeSettings(secret);
  const [failed, setFailed] = useState<FailedProbe | null>(null);
  useResultToast(`${probe.status}:${probe.submittedAt}`, () =>
    probe.isError ? { key: MODEL_PROBE_TOAST, tone: "error", title: m.probeFailedTitle, message: probeFailureText(probe.error), requestId: requestIdOf(probe.error) } : null,
  );
  const run = (input: ProbeInput, options: { key?: string | null; onSuccess?: (settings: SettingsDTO) => void } = {}) => {
    setFailed(null);
    secret.current = options.key ?? null;
    probe.mutate(input, {
      onSuccess: (response) => options.onSuccess?.(response.data),
      onError: (error) => setFailed({ failures: failuresOf(error), input }),
    });
  };
  return { run, failed, clearFailed: () => setFailed(null), pending: probe.isPending ? probe.variables : null, /** 这一页里刚检测成功过。 */ connected: probe.isSuccess };
}

export type ModelProbe = ReturnType<typeof useModelProbe>;
