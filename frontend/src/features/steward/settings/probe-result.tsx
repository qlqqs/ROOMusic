import type { ReactNode } from "react";
import { formatCount } from "../../../shared/lib/number";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, type Fact, FactList, FailureNotice, type MenuAction, useMenu } from "../../../shared/ui";
import { type NativeSearchSupport, nativeSearchSupports, type ProbeResultDTO, type Protocol, protocols, type SettingsDTO, type ToolSupport, toolSupports } from "../api/decoders";
import type { SettingsPatch } from "../api/endpoints";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { effectiveModelOf } from "../hooks/use-steward-settings";
import { failureKindLabel, nativeSearchLabels, probeStepLabels, protocolLabels, settingsFailureMessages, toolSupportLabels, visionLabels } from "./settings-messages";
import styles from "./settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type Overrides = NonNullable<SettingsPatch["overrides"]>;

/** 行尾的“修改”：显示两个字，读屏名称说明改的是哪一项。 */
function ModifyMenu({ label, actions, disabled }: { label: string; actions: readonly MenuAction[]; disabled: boolean }) {
  const m = useMessages(stewardMessages);
  const menu = useMenu({ label, actions });
  return (
    <>
      <Button {...menu.triggerProps} aria-label={label} disabled={disabled}>
        {m.modify}
      </Button>
      {menu.menu}
    </>
  );
}

/**
 * 检测结果：时间、服务商，接口类型、调用工具、自带搜索（C8）与看图片（只读，没测过按看不了处理）几行（已保存的结论可以“修改”，写进 overrides；改过的标出“手动修改”，可以改回检测结果），
 * 以及每一步失败的原因。settings 为 null 时是这次没有通过的检测（报告没有保存），只读。
 * report 为 null：检测结论被后端清掉了（改了接口类型、换了地址或密钥，合同 4.2 规则 2），只剩“接口类型”一行，并提示重新检测。
 */
export function ProbeResult({ report, probedAt, settings }: { report: ProbeResultDTO | null; probedAt: string | null; settings: SettingsDTO | null }) {
  const m = useMessages(stewardMessages);
  const update = useUpdateSettings();
  const probing = useProbePending();
  const overrides = settings?.overrides ?? {};
  const savedProtocol = settings === null || settings.protocol === "" ? undefined : settings.protocol;
  const protocol = overrides.protocol ?? report?.protocol ?? savedProtocol;
  const toolSupport = report === null ? null : (overrides.tool_support ?? report.tool_support);
  const nativeSearch = report === null ? null : (overrides.native_search ?? report.native_search ?? "unknown");
  // Responses 接口没有被检测确认时仍然可以手动选（C8），菜单与说明里提一句。手动改了接口类型后检测结论会被清掉（规则 2），说明按“手动选的”写。
  const responsesUnconfirmed = report?.responses_available !== true;
  const disabled = update.isPending || probing;
  // overrides 给出时整体替换（合同 4.2）：在已有的覆盖项上改一项。
  const write = (next: Overrides) => update.mutate({ overrides: next });
  const without = (key: keyof Overrides): Overrides => {
    const next = { ...overrides };
    delete next[key];
    return next;
  };
  const protocolActions: MenuAction[] = [
    ...protocols.map((value: Protocol) => ({
      id: value,
      label: protocolLabels[value],
      ...(value === protocol ? { hint: m.current } : {}),
      ...(value === "responses" && responsesUnconfirmed ? { description: m.responsesUnconfirmed } : {}),
      onSelect: () => write({ ...overrides, protocol: value }),
    })),
    ...(overrides.protocol === undefined ? [] : [{ id: "reset", label: m.resetToProbe, group: "reset", untitledGroup: true, onSelect: () => write(without("protocol")) }]),
  ];
  const toolActions: MenuAction[] = [
    ...toolSupports.map((value: ToolSupport) => ({ id: value, label: toolSupportLabels[value], ...(value === toolSupport ? { hint: m.current } : {}), onSelect: () => write({ ...overrides, tool_support: value }) })),
    ...(overrides.tool_support === undefined ? [] : [{ id: "reset", label: m.resetToProbe, group: "reset", untitledGroup: true, onSelect: () => write(without("tool_support")) }]),
  ];
  const searchActions: MenuAction[] = [
    ...nativeSearchSupports.map((value: NativeSearchSupport) => ({ id: value, label: nativeSearchLabels[value], ...(value === nativeSearch ? { hint: m.current } : {}), onSelect: () => write({ ...overrides, native_search: value }) })),
    ...(overrides.native_search === undefined ? [] : [{ id: "reset", label: m.resetToProbe, group: "reset", untitledGroup: true, onSelect: () => write(without("native_search")) }]),
  ];
  // 对话模型的上下文长度（端点报告了才有）；比管家第一轮所需的小时标红并提示。没报告时写“未报告”，说明管家需要多少，请用户自己核对。
  const contextLength = settings === null ? undefined : report?.models.find((model) => model.id === effectiveModelOf(settings))?.context_length;
  const requiredContext = settings?.required_context;
  const contextTooSmall = contextLength !== undefined && requiredContext !== undefined && contextLength < requiredContext;
  const contextUnknown = report !== null && contextLength === undefined && requiredContext !== undefined;
  const heading = settings === null ? m.probeUnsaved : report === null || probedAt === null ? m.noProbe : m.probedAt(formatDateTime(probedAt));
  const modify = (label: string, actions: MenuAction[]) => (settings === null ? null : <ModifyMenu label={label} actions={actions} disabled={disabled} />);
  const manual = <span className={styles.muted}>{m.manualChange}</span>;
  const facts: Fact[] = [
    {
      label: m.apiType,
      value: (
        <ProbeValue modify={modify(m.modifyApiType, protocolActions)}>
          {protocol === undefined ? m.unrecognized : protocolLabels[protocol]}
          {overrides.protocol === undefined ? null : manual}
        </ProbeValue>
      ),
    },
    ...(toolSupport === null
      ? []
      : [
          {
            label: m.toolCalls,
            value: (
              <ProbeValue modify={modify(m.modifyToolCalls, toolActions)}>
                <span className={toolSupport === "unsupported" ? styles.bad : undefined}>{toolSupportLabels[toolSupport]}</span>
                {overrides.tool_support === undefined ? null : manual}
              </ProbeValue>
            ),
          },
        ]),
    ...(nativeSearch === null
      ? []
      : [
          {
            label: m.nativeSearch,
            value: (
              <ProbeValue modify={modify(m.modifyNativeSearch, searchActions)}>
                {nativeSearchLabels[nativeSearch]}
                {overrides.native_search === undefined ? null : manual}
              </ProbeValue>
            ),
          },
        ]),
    ...(contextLength !== undefined
      ? [{ label: m.contextLength, value: <span className={contextTooSmall ? styles.bad : undefined}>{m.tokenCount(formatCount(contextLength))}</span> }]
      : contextUnknown
        ? [{ label: m.contextLength, value: <span className={styles.muted}>{m.notReported}</span> }]
        : []),
    ...(report === null ? [] : [{ label: m.vision, value: visionLabels[report.vision ?? "unknown"] }]),
    ...(report?.reasoning_effort === undefined ? [] : [{ label: m.effortLabel, value: report.reasoning_effort === "supported" ? m.adjustable : m.unsupportedIgnored }]),
  ];
  return (
    <section className={styles.probe} aria-label={m.probeResults} data-settings-flush="">
      <div className={styles.probeHead}>
        <span>{heading}</span>
        {report?.provider_name === undefined ? null : <span>{report.provider_name}</span>}
      </div>
      <FactList variant="ledger" items={facts} />
      {report?.failures === undefined || report.failures.length === 0 ? null : (
        <ul className={styles.failures} aria-label={m.failedSteps}>
          {report.failures.map((failure, index) => (
            <li key={index}>
              {probeStepLabels[failure.step]}
              {failure.protocol === undefined ? "" : m.protocolParen(protocolLabels[failure.protocol])}
              {m.failureKindSuffix(failureKindLabel(failure.error.kind))}
              {failure.error.status_code === undefined ? "" : m.statusSuffix(failure.error.status_code)}
              {failure.error.message === "" ? "" : m.failureKindSuffix(failure.error.message)}
            </li>
          ))}
        </ul>
      )}
      {settings !== null && report === null ? <p className={styles.note}>{m.probeStale}</p> : null}
      {settings !== null && toolSupport === "unsupported" ? (
        <p className={styles.note}>{m.noToolsNote}</p>
      ) : null}
      {settings !== null && toolSupport === "unconfirmed" && settings.model !== "" ? (
        <p className={styles.note}>{m.toolsUnconfirmedNote}</p>
      ) : null}
      {contextTooSmall ? <p className={styles.note}>{m.contextTooSmallNote(formatCount(requiredContext))}</p> : null}
      {contextUnknown ? <p className={styles.note}>{m.contextUnknownNote(formatCount(requiredContext))}</p> : null}
      {settings !== null && overrides.protocol === "responses" && responsesUnconfirmed ? (
        <p className={styles.note}>{m.responsesNote}</p>
      ) : null}
      {update.isError ? <FailureNotice error={update.error} context="write" messages={settingsFailureMessages} title={m.modifyFailed} /> : null}
    </section>
  );
}

/** 检测结果的值：文字（与“手动修改”）在左，“修改”菜单在右端。 */
function ProbeValue({ modify, children }: { modify: ReactNode; children: ReactNode }) {
  return (
    <span className={styles.probeValue}>
      <span className={styles.probeText}>{children}</span>
      {modify}
    </span>
  );
}
