import { useState } from "react";
import { ConfirmDialog, FailureNotice, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast } from "../../../shared/ui";
import { useSetSubsonicEnabled, useSubsonicSettings } from "../hooks/use-subsonic";
import { useMessages } from "../../../shared/i18n";
import { subsonicMessages } from "../messages";

/**
 * 设置 › 第三方客户端（管理员）：Subsonic 兼容接口的实例开关。打开直接生效；关闭会删掉全部登录密码副本，先确认一次。
 */
export function SubsonicAdminSettings() {
  const m = useMessages(subsonicMessages);
  const settings = useSubsonicSettings();
  const update = useSetSubsonicEnabled();
  const [confirmOff, setConfirmOff] = useState(false);
  // 关闭时的失败留在确认对话框里，其余弹在顶部。
  useMutationToast(update, { failure: confirmOff ? false : { title: m.changeFailed } });
  return (
    <QueryContent query={settings} loading={<Skeleton label={m.loadingSettings} lines={2} />}>
      {(data) => {
        const enabled = update.isPending ? update.variables : data.enabled;
        return (
          <>
            <SettingsGroup title={m.subsonicApi}>
              <SettingRow
                label={m.allowClients}
                description={m.allowClientsDescription}
              >
                {({ controlId, descriptionId }) => (
                  <Switch
                    id={controlId}
                    aria-describedby={descriptionId}
                    checked={enabled}
                    disabled={update.isPending}
                    onChange={(next) => {
                      update.reset();
                      if (next) update.mutate(true);
                      else setConfirmOff(true);
                    }}
                  />
                )}
              </SettingRow>
            </SettingsGroup>
            <ConfirmDialog
              open={confirmOff}
              title={m.disableQuestion}
              confirmLabel={m.disable}
              pending={update.isPending}
              error={update.isError ? <FailureNotice error={update.error} context="write" title={m.disableFailed} /> : undefined}
              onConfirm={() => update.mutate(false, { onSuccess: () => setConfirmOff(false) })}
              onCancel={() => {
                update.reset();
                setConfirmOff(false);
              }}
            >
              {m.disableBody}
            </ConfirmDialog>
          </>
        );
      }}
    </QueryContent>
  );
}
