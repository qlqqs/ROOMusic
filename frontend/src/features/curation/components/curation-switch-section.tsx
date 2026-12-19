import { Link } from "@tanstack/react-router";
import { ChevronRight, Pause, Play } from "lucide-react";
import { useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, CheckboxRow, ConfirmDialog, FailureNotice, IconLink, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch } from "../../../shared/ui";
import type { CurationSettingsDTO, CurationSourceDTO } from "../api/decoders";
import { sentToSourceText } from "../curation-text";
import { type CurationSettingsChange, useCurationSettings, useCurationSources, useUpdateCurationSettings } from "../hooks/use-curation";
import styles from "./curation-sections.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";
import { type CurationLayer, LAYER_KEYS } from "./redo-actions";

/** 总开关那一行的说明：开着时写谁在什么时候打开；打开它的管理员不可用时说明后台已停止；关着时说明打开后会做什么。 */
function switchDescription(settings: CurationSettingsDTO): string {
  const m = messagesFor(curationMessages);
  if (!settings.enabled) return m.switchOffDescription;
  if (settings.inactive_reason === "enabler_unavailable") return m.enablerGone;
  return m.enabledBy(settings.enabled_by?.username ?? null, settings.enabled_at === null ? null : formatDateTime(settings.enabled_at));
}

/**
 * 后台处理 › “自动整理”：总开关，开着时开关左侧是暂停/继续（暂停时前面写“已暂停”），下面一行外部来源的开启数，链到曲库 › 外部来源。
 * 打开总开关意味着向外部服务发送查询并使用它们的资料，这一步由人确认（ADR 0006 第 10 节）：从关到开先弹确认框，列出当前开着的源会收到什么；
 * 当前管理员配了模型时，确认框里可以同时勾选开启模型修正、模型判断，和启用在同一个请求里提交。关闭与暂停不确认。
 * 保存中显示要改成的值，失败时回到服务器的值并就近提示。modelConfigured：当前管理员在 Agent 设置里配了对话模型（启用后他就是开启者）。
 */
export function CurationSwitchSection({ modelConfigured }: { modelConfigured: boolean }) {
  const m = useMessages(curationMessages);
  const settings = useCurationSettings();
  const sources = useCurationSources();
  const update = useUpdateCurationSettings();
  const [confirming, setConfirming] = useState(false);

  const pendingEnabled = update.isPending ? update.variables.enabled : undefined;
  const pendingPaused = update.isPending ? update.variables.paused : undefined;
  const enabledSources = sources.data?.items.filter((source) => source.enabled).length;

  return (
    <SettingsGroup title={m.curation} footer={update.isError ? <FailureNotice error={update.error} context="write" title={m.changeFailed} /> : null}>
      <QueryContent query={settings} loading={<Skeleton label={m.loadingSettings} lines={2} />}>
        {(data) => {
          const enabled = pendingEnabled ?? data.enabled;
          const paused = pendingPaused ?? data.paused;
          const stopped = data.inactive_reason === "enabler_unavailable";
          return (
            <>
              <SettingRow label={m.curation} description={switchDescription(data)}>
                {({ controlId, descriptionId }) => (
                  <span className={styles.switchControls}>
                    {enabled && !stopped ? (
                      <>
                        {paused ? <span className={styles.pausedTag}>{m.pausedTag}</span> : null}
                        <Button
                          variant="icon"
                          icon={paused ? <Play size={16} /> : <Pause size={16} />}
                          label={paused ? m.resumeNamed(m.curation) : m.pauseNamed(m.curation)}
                          disabled={update.isPending}
                          onClick={() => update.mutate({ paused: !paused })}
                        />
                      </>
                    ) : null}
                    <Switch
                      id={controlId}
                      aria-describedby={descriptionId}
                      checked={enabled}
                      disabled={update.isPending}
                      onChange={(checked) => (checked ? setConfirming(true) : update.mutate({ enabled: false }))}
                    />
                  </span>
                )}
              </SettingRow>
              {enabled ? (
                <SettingRow label={m.externalSources} nested plainLabel>
                  <span className={styles.switchControls}>
                    {enabledSources === undefined ? null : <span className={styles.value}>{m.sourcesOn(enabledSources)}</span>}
                    <IconLink label={m.manageSources} icon={<ChevronRight size={16} />} renderLink={(props) => <Link to="/settings/library" search={{ tab: "sources" }} {...props} />} />
                  </span>
                </SettingRow>
              ) : null}
            </>
          );
        }}
      </QueryContent>
      <EnableDialog
        open={confirming}
        sources={sources.data?.items}
        modelConfigured={modelConfigured}
        onCancel={() => setConfirming(false)}
        onConfirm={(change) => {
          setConfirming(false);
          update.mutate(change);
        }}
      />
    </SettingsGroup>
  );
}

/** 启用确认框：外部来源会收到什么；配了模型时可以同时开启模型各层（默认不勾）。每次打开都从不勾开始。 */
function EnableDialog({
  open,
  sources,
  modelConfigured,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  sources: readonly CurationSourceDTO[] | undefined;
  modelConfigured: boolean;
  onCancel: () => void;
  onConfirm: (change: CurationSettingsChange) => void;
}) {
  const m = useMessages(curationMessages);
  const [chosen, setChosen] = useState<ReadonlySet<CurationLayer>>(new Set());
  const close = () => setChosen(new Set());
  const layers: readonly { layer: CurationLayer; name: string; hint: string }[] = [
    { layer: "correction", name: m.modelCorrection, hint: m.enableCorrectionHint },
    { layer: "judgement", name: m.modelJudgement, hint: m.enableJudgementHint },
    { layer: "description", name: m.modelDescription, hint: m.enableDescriptionHint },
  ];
  return (
    <ConfirmDialog
      open={open}
      title={m.enableQuestion}
      confirmLabel={m.enable}
      onCancel={() => {
        close();
        onCancel();
      }}
      onConfirm={() => {
        const change: CurationSettingsChange = { enabled: true };
        if (modelConfigured) for (const layer of chosen) change[LAYER_KEYS[layer][0]] = true;
        close();
        onConfirm(change);
      }}
    >
      <EnableConsent sources={sources} />
      {modelConfigured ? (
        <fieldset className={styles.layerChoices}>
          <legend>{m.alsoEnableModel}</legend>
          {layers.map(({ layer, name, hint }) => (
            <CheckboxRow
              key={layer}
              checked={chosen.has(layer)}
              description={hint}
              onChange={(event) => {
                const next = new Set(chosen);
                if (event.target.checked) next.add(layer);
                else next.delete(layer);
                setChosen(next);
              }}
            >
              {name}
            </CheckboxRow>
          ))}
        </fieldset>
      ) : (
        <p className={styles.groupNote}>{m.noModelForLayers}</p>
      )}
    </ConfirmDialog>
  );
}

/** 打开前的说明：这台服务器会直接连接哪些网站、各自收到什么；不发送什么；之后不再逐项询问。 */
function EnableConsent({ sources }: { sources: readonly CurationSourceDTO[] | undefined }) {
  const m = useMessages(curationMessages);
  const enabled = (sources ?? []).filter((source) => source.enabled);
  return (
    <div className={styles.consent}>
      <p>{m.enableIntro}</p>
      {enabled.length === 0 ? (
        <p>{m.noSourcesEnabled}</p>
      ) : (
        <ul>
          {enabled.map((source) => (
            <li key={source.id}>
              <strong>{source.name}</strong>
              {source.keys?.some((key) => !key.configured && key.optional !== true) === true ? m.afterKey : ""}{m.sentDelimiter}{sentToSourceText(source)}
            </li>
          ))}
        </ul>
      )}
      <p>{m.enableOutro}</p>
    </div>
  );
}
