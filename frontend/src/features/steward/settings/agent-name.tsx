import { type FormEvent, useState } from "react";
import { Button, FieldError, SettingRow, SettingsGroup, useMutationToast } from "../../../shared/ui";
import { MAX_DISPLAY_NAME, type SettingsDTO } from "../api/decoders";
import { useProbePending, useUpdateSettings } from "../hooks/use-agent-settings";
import { defaultStewardName } from "../hooks/use-steward-settings";
import { settingsFailureMessages } from "./settings-messages";
import styles from "./settings.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/** 名字的长度按 Unicode 字符计（与后端的 20 字上限一致）。 */
const characters = (text: string) => [...text].length;

/**
 * 名称：保存时只提交 display_name，留空就用默认名字。成功后设置查询直接换成响应，侧栏、标签栏、面板标题与输入框提示不刷新就变。
 */
export function AgentName({ settings }: { settings: SettingsDTO }) {
  const m = useMessages(stewardMessages);
  const update = useUpdateSettings();
  useMutationToast(update, { success: m.saved, failure: { title: m.saveNameFailed, messages: settingsFailureMessages } });
  // 检测会保存整份设置：检测进行中先不改名，免得两次保存交错。
  const probing = useProbePending();
  const [value, setValue] = useState(settings.display_name);
  const trimmed = value.trim();
  const tooLong = characters(trimmed) > MAX_DISPLAY_NAME;
  const unchanged = trimmed === settings.display_name;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (tooLong || unchanged || update.isPending || probing) return;
    update.mutate({ display_name: trimmed }, { onSuccess: (response) => setValue(response.data.display_name) });
  };
  return (
    <SettingsGroup>
      <SettingRow label={m.nameTitle} description={m.nameHint(defaultStewardName())}>
        {({ controlId, descriptionId }) => (
          <form className={styles.nameForm} onSubmit={submit}>
            <div className={styles.inline}>
              <input id={controlId} className={styles.input} value={value} placeholder={defaultStewardName()} aria-describedby={descriptionId} aria-invalid={tooLong ? true : undefined} onChange={(event) => setValue(event.target.value)} />
              <Button type="submit" variant="primary" busy={update.isPending} disabled={tooLong || unchanged || probing}>
                {m.save}
              </Button>
            </div>
            {tooLong ? <FieldError>{m.nameTooLong(MAX_DISPLAY_NAME)}</FieldError> : null}
          </form>
        )}
      </SettingRow>
    </SettingsGroup>
  );
}
