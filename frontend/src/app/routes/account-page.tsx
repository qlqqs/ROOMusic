import { useMemo } from "react";
import { ChangePasswordButton, roleLabel, useViewerScope } from "../../features/auth";
import { usePlayerSelector, type PlaybackDeviceRow } from "../../features/player";
import { ScrobblingSettings } from "../../features/scrobbling";
import { ClientConnectionSettings, type JukeboxZoneOption, useRefreshApiKeys } from "../../features/subsonic";
import { useRefreshAccessTokens } from "../../features/steward";
import { Page, SettingRow, SettingsGroup } from "../../shared/ui";
import styles from "./account-page.module.css";
import { messagesFor, useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 点唱机能控制的播放区：每台设备一个；作为成员加入了别人编组的设备不单列，编组按主设备列出并带台数。 */
export function jukeboxZoneOptions(rows: readonly PlaybackDeviceRow[]): JukeboxZoneOption[] {
  return rows
    .filter((row) => row.device.group?.role !== "member")
    .map(({ device, zone }) => {
      const members = zone?.group?.members.length ?? 0;
      return { id: device.zoneId, label: members > 0 ? messagesFor(routeMessages).groupedZone(device.name, members + 1) : device.name };
    });
}

/** 设置 › 账号：当前账号的用户名、角色与修改密码一张卡片；实例开启 Subsonic 接口时，下面再有“第三方客户端”一组；最后是“听歌同步”（Last.fm、ListenBrainz）。所有登录用户都能用。 */
export function AccountPage() {
  const m = useMessages(routeMessages);
  const { viewer } = useViewerScope();
  const rows = usePlayerSelector((snapshot) => snapshot.devices);
  const restoring = usePlayerSelector((snapshot) => snapshot.restoring);
  const zones = useMemo(() => (restoring ? null : jukeboxZoneOptions(rows)), [restoring, rows]);
  const refreshApiKeys = useRefreshApiKeys();
  const refreshAccessTokens = useRefreshAccessTokens();
  return (
    <Page title={m.account}>
      <SettingsGroup>
        <SettingRow label={m.username} plainLabel>
          <span className={styles.value}>{viewer.username}</span>
        </SettingRow>
        <SettingRow label={m.role} plainLabel>
          <span className={styles.value}>{roleLabel(viewer.role)}</span>
        </SettingRow>
        <SettingRow label={m.password} plainLabel>
          <ChangePasswordButton
            onChanged={() => {
              // 改密作废了这个账号的 Subsonic 密钥与管家访问令牌，两个列表都要重读。
              refreshApiKeys();
              refreshAccessTokens();
            }}
          />
        </SettingRow>
      </SettingsGroup>
      <ClientConnectionSettings zones={zones} />
      <ScrobblingSettings />
    </Page>
  );
}
