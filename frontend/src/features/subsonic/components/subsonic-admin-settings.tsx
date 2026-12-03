import { useState } from "react";
import { ConfirmDialog, FailureNotice, QueryContent, SettingRow, SettingsGroup, Skeleton, Switch, useMutationToast } from "../../../shared/ui";
import { useSetSubsonicEnabled, useSubsonicSettings } from "../hooks/use-subsonic";

/**
 * 设置 › 第三方客户端（管理员）：Subsonic 兼容接口的实例开关。打开直接生效；关闭会删掉全部登录密码副本，先确认一次。
 */
export function SubsonicAdminSettings() {
  const settings = useSubsonicSettings();
  const update = useSetSubsonicEnabled();
  const [confirmOff, setConfirmOff] = useState(false);
  // 关闭时的失败留在确认对话框里，其余弹在顶部。
  useMutationToast(update, { failure: confirmOff ? false : { title: "无法更改设置" } });
  return (
    <QueryContent query={settings} loading={<Skeleton label="正在加载第三方客户端设置…" lines={2} />}>
      {(data) => {
        const enabled = update.isPending ? update.variables : data.enabled;
        return (
          <>
            <SettingsGroup title="Subsonic 兼容接口">
              <SettingRow
                label="允许第三方客户端连接"
                description="Symfonium、Feishin、Amperfy 等客户端可以使用成员的用户名和登录密码连接。"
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
              title="停用第三方客户端连接？"
              confirmLabel="停用"
              pending={update.isPending}
              error={update.isError ? <FailureNotice error={update.error} context="write" title="无法停用" /> : undefined}
              onConfirm={() => update.mutate(false, { onSuccess: () => setConfirmOff(false) })}
              onCancel={() => {
                update.reset();
                setConfirmOff(false);
              }}
            >
              已连接的客户端将立即无法使用，保存的登录密码副本将全部删除。重新启用后，成员需要重新登录网页，或在账号页确认一次密码。
            </ConfirmDialog>
          </>
        );
      }}
    </QueryContent>
  );
}
