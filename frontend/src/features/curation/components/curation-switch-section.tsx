import { Pause, Play } from "lucide-react";
import { useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch } from "../../../shared/ui";
import type { CurationSettingsDTO, CurationSourceDTO } from "../api/decoders";
import { sentToSourceText } from "../curation-text";
import { useCurationSettings, useCurationSources, useUpdateCurationSettings } from "../hooks/use-curation";
import styles from "./curation-sections.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { curationMessages } from "../messages";

/** 总开关那一行的说明：开着时写谁在什么时候打开；打开它的管理员不可用时说明后台已停止；关着时说明打开后会做什么。 */
function switchDescription(settings: CurationSettingsDTO): string {
  const m = messagesFor(curationMessages);
  if (!settings.enabled) return m.switchOffDescription;
  if (settings.inactive_reason === "enabler_unavailable") return m.enablerGone;
  return m.enabledBy(settings.enabled_by?.username ?? null, settings.enabled_at === null ? null : formatDateTime(settings.enabled_at));
}

/**
 * “自动整理”卡片：总开关与暂停。打开总开关意味着向外部服务发送查询并使用它们的资料，这一步由人确认（ADR 0006 第 10 节），
 * 所以从关到开先弹确认框，列出当前开着的源会收到什么；关闭与暂停不确认。暂停只在总开关开着时出现（从属项随开关出现）：
 * 不用开关（“开”到底是在跑还是停了说不清），这一行写当前状态（运行中、已暂停），右边一个按钮做相反的事（暂停、继续）。
 * 保存中显示要改成的值，失败时回到服务器的值并就近提示。
 */
export function CurationSwitchSection() {
  const m = useMessages(curationMessages);
  const settings = useCurationSettings();
  const sources = useCurationSources();
  const update = useUpdateCurationSettings();
  const [confirming, setConfirming] = useState(false);

  const pendingEnabled = update.isPending ? update.variables.enabled : undefined;
  const pendingPaused = update.isPending ? update.variables.paused : undefined;

  return (
    <SettingsGroup
      title={m.curation}
      footer={update.isError ? <FailureNotice error={update.error} context="write" title={m.changeFailed} /> : null}
    >
      <QueryContent query={settings} loading={<Skeleton label={m.loadingSettings} lines={2} />}>
        {(data) => {
          const enabled = pendingEnabled ?? data.enabled;
          return (
            <>
              <SettingRow label={m.curation} description={switchDescription(data)}>
                {({ controlId, descriptionId }) => (
                  <Switch
                    id={controlId}
                    aria-describedby={descriptionId}
                    checked={enabled}
                    disabled={update.isPending}
                    onChange={(checked) => (checked ? setConfirming(true) : update.mutate({ enabled: false }))}
                  />
                )}
              </SettingRow>
              {enabled ? <PauseRow paused={pendingPaused ?? data.paused} stopped={data.inactive_reason === "enabler_unavailable"} saving={pendingPaused !== undefined} busy={update.isPending} onChange={(paused) => update.mutate({ paused })} /> : null}
            </>
          );
        }}
      </QueryContent>
      <ConfirmDialog
        open={confirming}
        title={m.enableQuestion}
        confirmLabel={m.enable}
        onCancel={() => setConfirming(false)}
        onConfirm={() => {
          setConfirming(false);
          update.mutate({ enabled: true });
        }}
      >
        <EnableConsent sources={sources.data?.items} />
      </ConfirmDialog>
    </SettingsGroup>
  );
}

/**
 * 暂停一行：名称是当前状态，说明写这个状态意味着什么，按钮切到另一个状态；保存中显示要改成的状态，按钮写“正在…”。
 * 开启者不可用、后台已经停了（总开关的说明写了原因）时不写“运行中”。
 */
function PauseRow({ paused, stopped, saving, busy, onChange }: { paused: boolean; stopped: boolean; saving: boolean; busy: boolean; onChange: (paused: boolean) => void }) {
  const m = useMessages(curationMessages);
  const verb = paused ? m.resume : m.pause;
  return (
    <SettingRow
      label={paused ? m.backgroundPaused : stopped ? m.backgroundStopped : m.backgroundRunning}
      description={paused ? m.pausedDescription : m.runningDescription}
      nested
      plainLabel
    >
      {({ descriptionId }) => (
        <Button variant="outline" icon={paused ? <Play size={16} /> : <Pause size={16} />} aria-describedby={descriptionId} busy={busy} onClick={() => onChange(!paused)}>
          {saving ? (paused ? m.pausing : m.resuming) : verb}
        </Button>
      )}
    </SettingRow>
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
