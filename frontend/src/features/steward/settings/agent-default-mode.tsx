import { FailureNotice, Segmented, SettingRow, SettingsGroup, StatusTag } from "../../../shared/ui";
import { modeInfo, selectableModes } from "../components/mode-menu";
import type { SettingsDTO, StewardMode } from "../api/decoders";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { settingsFailureMessages } from "./settings-messages";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 模式：新会话默认用哪一档。选中即保存（只提交 default_mode），说明跟着当前选中的一档变。
 * 已有的会话不受影响；输入框下的模式菜单（或 Shift+Tab）仍可为这一次会话另选。
 */
export function AgentDefaultMode({ settings }: { settings: SettingsDTO }) {
  const m = useMessages(stewardMessages);
  const update = useUpdateSettings();
  // 检测会保存整份设置：检测进行中先不改，免得两次保存交错。
  const probing = useProbePending();
  const current = update.isPending && update.variables.default_mode !== undefined ? update.variables.default_mode : settings.default_mode;
  return (
    <SettingsGroup title={m.modeTitle} status={update.isSuccess ? <StatusTag>{m.saved}</StatusTag> : null}>
      <SettingRow label={m.newSessionDefault} description={m.newSessionHint(modeInfo[current].description)}>
        {(ids) => (
          <Segmented<StewardMode>
            {...ids}
            options={selectableModes.map((mode) => ({ value: mode, label: modeInfo[mode].name }))}
            value={current}
            disabled={update.isPending || probing}
            onChange={(mode) => {
              if (mode !== settings.default_mode) update.mutate({ default_mode: mode });
            }}
          />
        )}
      </SettingRow>
      {update.isError ? <FailureNotice error={update.error} context="write" messages={settingsFailureMessages} title={m.saveModeFailed} /> : null}
    </SettingsGroup>
  );
}
