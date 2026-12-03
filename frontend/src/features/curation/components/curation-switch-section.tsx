import { Pause, Play } from "lucide-react";
import { useState } from "react";
import { formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, FailureNotice, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch } from "../../../shared/ui";
import type { CurationSettingsDTO, CurationSourceDTO } from "../api/decoders";
import { SEARCH_ONLY_CAPABILITIES } from "../api/plugins";
import { sentToSourceText } from "../curation-text";
import { useCurationSettings, useCurationSources, useUpdateCurationSettings } from "../hooks/use-curation";
import styles from "./curation-sections.module.css";

/** 总开关那一行的说明：开着时写谁在什么时候打开；打开它的管理员不可用时说明后台已停止；关着时说明打开后会做什么。 */
function switchDescription(settings: CurationSettingsDTO): string {
  if (!settings.enabled) return "打开后，后台会查询外部源并自动补全资料。已写入的内容随时可以撤销。";
  if (settings.inactive_reason === "enabler_unavailable") return "打开它的管理员已不可用，后台已经停止。";
  const who = settings.enabled_by === null ? "" : `由 ${settings.enabled_by.username} `;
  const when = settings.enabled_at === null ? "" : `于 ${formatDateTime(settings.enabled_at)} `;
  return `${who}${when}打开。关闭后后台停止查询，已写入的内容仍可按来源撤销。`;
}

/**
 * “自动整理”卡片：总开关与暂停。打开总开关意味着向外部服务发送查询并使用它们的资料，这一步由人确认（ADR 0006 第 10 节），
 * 所以从关到开先弹确认框，列出当前开着的源会收到什么；关闭与暂停不确认。暂停只在总开关开着时出现（从属项随开关出现）：
 * 不用开关（“开”到底是在跑还是停了说不清），这一行写当前状态（运行中、已暂停），右边一个按钮做相反的事（暂停、继续）。
 * 保存中显示要改成的值，失败时回到服务器的值并就近提示。
 */
export function CurationSwitchSection() {
  const settings = useCurationSettings();
  const sources = useCurationSources();
  const update = useUpdateCurationSettings();
  const [confirming, setConfirming] = useState(false);

  const pendingEnabled = update.isPending ? update.variables.enabled : undefined;
  const pendingPaused = update.isPending ? update.variables.paused : undefined;

  return (
    <SettingsGroup
      title="自动整理"
      footer={update.isError ? <FailureNotice error={update.error} context="write" title="设置没有改成" /> : null}
    >
      <QueryContent query={settings} loading={<Skeleton label="正在加载自动整理设置" lines={2} />}>
        {(data) => {
          const enabled = pendingEnabled ?? data.enabled;
          return (
            <>
              <SettingRow label="自动整理" description={switchDescription(data)}>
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
        title="打开自动整理？"
        confirmLabel="打开"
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
  const verb = paused ? "继续" : "暂停";
  return (
    <SettingRow
      label={paused ? "后台已暂停" : stopped ? "后台未运行" : "后台运行中"}
      description={paused ? "匹配与下载已停下，已写入的内容不变。" : "暂停后匹配与下载停下，已写入的内容不变。"}
      nested
      plainLabel
    >
      {({ descriptionId }) => (
        <Button variant="outline" icon={paused ? <Play size={16} /> : <Pause size={16} />} aria-describedby={descriptionId} busy={busy} onClick={() => onChange(!paused)}>
          {saving ? (paused ? "正在暂停" : "正在继续") : verb}
        </Button>
      )}
    </SettingRow>
  );
}

/** 打开前的说明：这台服务器会直接连接哪些网站、各自收到什么；不发送什么；之后不再逐项询问。 */
function EnableConsent({ sources }: { sources: readonly CurationSourceDTO[] | undefined }) {
  const enabled = (sources ?? []).filter((source) => source.enabled && source.capabilities.some((capability) => !SEARCH_ONLY_CAPABILITIES.includes(capability)));
  return (
    <div className={styles.consent}>
      <p>打开之后，这台服务器会在后台直接连接下面这些网站，把曲库和它们的资料对上，自动补全封面、歌词与空着的信息：</p>
      {enabled.length === 0 ? (
        <p>自动整理可使用的外部源目前都未启用。</p>
      ) : (
        <ul>
          {enabled.map((source) => (
            <li key={source.id}>
              <strong>{source.name}</strong>
              {source.keys?.some((key) => !key.configured && key.optional !== true) === true ? "（填入密钥后）" : ""}：{sentToSourceText(source)}
            </li>
          ))}
        </ul>
      )}
      <p>不发送音频、文件路径与这台服务器的信息。之后不再逐项询问；每一项自动修改都可以撤销。</p>
    </div>
  );
}
