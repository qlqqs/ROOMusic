import { useId } from "react";
import { OptionCard, SettingsGroup, useMutationToast } from "../../../shared/ui";
import { modeInfo, selectableModes } from "../components/mode-menu";
import type { SettingsDTO } from "../api/decoders";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { settingsFailureMessages } from "./settings-messages";
import styles from "./settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 新对话的默认模式：三张并排的单选卡片，选中即保存（只提交 default_mode）。
 * 已有的会话不受影响；输入框下的模式菜单（或 Shift+Tab）仍可为这一次会话另选。
 */
export function AgentDefaultMode({ settings }: { settings: SettingsDTO }) {
  const m = useMessages(stewardMessages);
  const name = useId();
  const update = useUpdateSettings();
  useMutationToast(update, { success: m.saved, failure: { title: m.saveModeFailed, messages: settingsFailureMessages } });
  // 检测会保存整份设置：检测进行中先不改，免得两次保存交错。
  const probing = useProbePending();
  const current = update.isPending && update.variables.default_mode !== undefined ? update.variables.default_mode : settings.default_mode;
  return (
    <SettingsGroup title={m.newSessionDefault}>
      <div role="radiogroup" aria-label={m.newSessionDefault} className={styles.modes}>
        {selectableModes.map((mode) => {
          const { name: title, icon: Icon, description } = modeInfo[mode];
          return (
            <OptionCard
              key={mode}
              type="radio"
              name={name}
              value={mode}
              checked={mode === current}
              disabled={update.isPending || probing}
              onChange={() => {
                if (mode !== settings.default_mode) update.mutate({ default_mode: mode });
              }}
              title={
                <span className={styles.modeTitle}>
                  <Icon size={16} aria-hidden="true" />
                  {title}
                </span>
              }
              description={description}
            />
          );
        })}
      </div>
    </SettingsGroup>
  );
}
