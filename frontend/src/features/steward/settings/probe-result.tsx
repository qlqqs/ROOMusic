import { ChevronDown, CircleAlert, Info } from "lucide-react";
import type { ReactNode } from "react";
import { formatCount, formatTokens } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { type MenuAction, useMenu } from "../../../shared/ui";
import { effectiveNativeSearch, nativeSearchSupports, protocols, type SettingsDTO, toolSupports } from "../api/decoders";
import type { SettingsPatch } from "../api/endpoints";
import { effectiveModelOf } from "../hooks/use-steward-settings";
import { FailureList } from "./probe-failures";
import { nativeSearchLabels, protocolNames, toolSupportLabels, visionLabels } from "./settings-messages";
import styles from "./settings.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type Overrides = NonNullable<SettingsPatch["overrides"]>;

/** 一条问题：blocking 是必须处理才能正常使用的，其余只是提醒。 */
type Problem = { id: string; blocking: boolean; text: string };

/** 对话模型的上下文长度（端点报告了才有）。 */
function contextLengthOf(settings: SettingsDTO): number | undefined {
  return settings.probe_result?.models.find((model) => model.id === effectiveModelOf(settings))?.context_length;
}

function toolSupportOf(settings: SettingsDTO) {
  return settings.probe_result === null ? null : (settings.overrides.tool_support ?? settings.probe_result.tool_support);
}

/** 当前设置里的问题与提醒，写明原因与办法。 */
export function problemsOf(settings: SettingsDTO): Problem[] {
  const m = messagesFor(stewardMessages);
  const { probe_result: report, required_context: required } = settings;
  const context = contextLengthOf(settings);
  const tools = toolSupportOf(settings);
  const problems: (Problem | false)[] = [
    settings.key_needs_reentry && { id: "key", blocking: true, text: m.keyUnreadable },
    report === null && { id: "stale", blocking: false, text: m.probeStale },
    tools === "unsupported" && { id: "tools", blocking: true, text: m.noToolsNote },
    context !== undefined && required !== undefined && context < required && { id: "context", blocking: true, text: m.contextTooSmallNote(formatCount(required)) },
    tools === "unconfirmed" && { id: "tools-unconfirmed", blocking: false, text: m.toolsUnconfirmedNote },
    report !== null && context === undefined && required !== undefined && { id: "context-unknown", blocking: false, text: m.contextUnknownNote(formatCount(required)) },
    settings.overrides.protocol === "responses" && report?.responses_available !== true && { id: "responses", blocking: false, text: m.responsesNote },
  ];
  return problems.filter((problem) => problem !== false);
}

export function ProbeProblems({ problems }: { problems: readonly Problem[] }) {
  if (problems.length === 0) return null;
  return (
    <ul className={styles.problems} data-settings-flush="">
      {problems.map((problem) => (
        <li key={problem.id} data-blocking={problem.blocking ? "" : undefined}>
          {problem.blocking ? <CircleAlert size={16} aria-hidden="true" /> : <Info size={16} aria-hidden="true" />}
          <span>{problem.text}</span>
        </li>
      ))}
    </ul>
  );
}

/**
 * 六格检测结果。接口类型、调用工具、自带搜索可以点开修改，写进 overrides（整体替换，所以在已有的上面改一项）；改过的标“手动修改”，可以改回。
 * 检测结果失效后（合同 4.2 规则 2）只剩接口类型一格。
 */
export function ProbeFacts({ settings, disabled, onModify }: { settings: SettingsDTO; disabled: boolean; onModify: (overrides: Overrides) => void }) {
  const m = useMessages(stewardMessages);
  const { overrides, probe_result: report } = settings;
  const saved = settings.protocol === "" ? undefined : settings.protocol;
  const protocol = overrides.protocol ?? report?.protocol ?? saved;
  const tools = toolSupportOf(settings);
  const native = effectiveNativeSearch(settings);
  const context = contextLengthOf(settings);
  const contextTooSmall = context !== undefined && settings.required_context !== undefined && context < settings.required_context;

  /** 一项可改的结论：每个取值一项，改过的末尾多“改回检测结果”。 */
  function actionsOf<K extends "protocol" | "tool_support" | "native_search">(key: K, values: readonly NonNullable<Overrides[K]>[], labels: Readonly<Record<string, string>>, current: string | undefined, describe?: (value: string) => string | undefined): MenuAction[] {
    const actions: MenuAction[] = values.map((value) => {
      const description = describe?.(value);
      return {
        id: value,
        label: labels[value] ?? value,
        ...(value === current ? { hint: m.current } : {}),
        ...(description === undefined ? {} : { description }),
        onSelect: () => onModify({ ...overrides, [key]: value }),
      };
    });
    if (overrides[key] === undefined) return actions;
    const { [key]: _removed, ...rest } = overrides;
    return [...actions, { id: "reset", label: m.resetToProbe, group: "reset", untitledGroup: true, onSelect: () => onModify(rest) }];
  }

  return (
    <section className={styles.probe} aria-label={m.probeResults} data-settings-flush="">
      <dl className={styles.facts} data-single={report === null ? "" : undefined}>
        <Fact label={m.apiType} manual={overrides.protocol !== undefined}>
          <FactMenu
            label={m.modifyApiType}
            value={protocol === undefined ? m.unrecognized : protocolNames[protocol]}
            disabled={disabled}
            // Responses 没有被检测确认时仍然可以手动选（C8），菜单里提一句。
            actions={actionsOf("protocol", protocols, protocolNames, protocol, (value) => (value === "responses" && report?.responses_available !== true ? m.responsesUnconfirmed : undefined))}
          />
        </Fact>
        {report === null || tools === null ? null : (
          <>
            <Fact label={m.toolCalls} manual={overrides.tool_support !== undefined}>
              <FactMenu label={m.modifyToolCalls} value={toolSupportLabels[tools]} bad={tools === "unsupported"} disabled={disabled} actions={actionsOf("tool_support", toolSupports, toolSupportLabels, tools)} />
            </Fact>
            <Fact label={m.nativeSearch} manual={overrides.native_search !== undefined}>
              <FactMenu label={m.modifyNativeSearch} value={nativeSearchLabels[native]} disabled={disabled} actions={actionsOf("native_search", nativeSearchSupports, nativeSearchLabels, native)} />
            </Fact>
            <Fact label={m.contextLength}>
              {context === undefined ? (
                <span className={styles.muted}>{m.notReported}</span>
              ) : (
                <span className={contextTooSmall ? styles.bad : undefined} title={m.tokenCount(formatCount(context))}>
                  {formatTokens(context)}
                </span>
              )}
            </Fact>
            <Fact label={m.vision}>{visionLabels[report.vision ?? "unknown"]}</Fact>
            <Fact label={m.effortLabel}>{report.reasoning_effort === undefined ? m.unconfirmed : report.reasoning_effort === "supported" ? m.adjustable : m.unsupported}</Fact>
          </>
        )}
      </dl>
      {report === null ? null : <FailureList failures={report.failures ?? []} />}
      {report === null || settings.probed_at === null ? null : <p className={styles.probedAt}>{m.probedAt(formatDateTime(settings.probed_at))}</p>}
    </section>
  );
}

function Fact({ label, manual = false, children }: { label: string; manual?: boolean; children: ReactNode }) {
  const m = useMessages(stewardMessages);
  return (
    <div className={styles.fact}>
      <dt>{label}</dt>
      <dd>
        {children}
        {manual ? <span className={styles.manual}>{m.manualChange}</span> : null}
      </dd>
    </div>
  );
}

function FactMenu({ label, value, bad = false, disabled, actions }: { label: string; value: string; bad?: boolean; disabled: boolean; actions: readonly MenuAction[] }) {
  const m = useMessages(stewardMessages);
  const menu = useMenu({ label, actions });
  return (
    <>
      <button type="button" className={styles.factButton} {...menu.triggerProps} aria-label={m.labelValue(label, value)} disabled={disabled}>
        <span className={bad ? styles.bad : undefined}>{value}</span>
        <ChevronDown size={14} aria-hidden="true" />
      </button>
      {menu.menu}
    </>
  );
}
