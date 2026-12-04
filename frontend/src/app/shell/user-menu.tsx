import { useNavigate } from "@tanstack/react-router";
import { LogOut, Settings, UserRound } from "lucide-react";
import { roleLabel, useLogout, useViewerScope } from "../../features/auth";
import { setColorSchemePreference, useColorScheme, type ColorSchemePreference } from "../../shared/lib/color-scheme";
import { Avatar, Button, FailureNotice, useMenu, useTooltip } from "../../shared/ui";
import { colorSchemeOptions } from "./color-scheme-switch";
import { localeOptions } from "./locale-switch";
import styles from "./user-menu.module.css";
import { LOCALE_SWITCH_ENABLED, setLocalePreference, useLocale, useMessages, type LocalePreference } from "../../shared/i18n";
import { shellMessages } from "./messages";

// 退出登录单独一组的分组键：前一组以用户名为键（也是组标题），用户名可以是任何文字，但存不进 NUL（PostgreSQL 的 text 不收），所以两组不会撞名而合并。
const LOGOUT_GROUP = "\u0000logout";
const APPEARANCE_GROUP = "\u0000appearance";

/**
 * 顶栏右端的当前用户：一个头像按钮，点开向下弹出菜单（标题是用户名，账号、设置；「外观」一行三个配色图标，「语言」一行三个语言图标；最后一组退出登录）。
 * 用户名与角色在悬停提示和读屏名里。退出要等后端确认，失败时在头像下方浮出提示与重试，不假装已退出。
 */
export function UserMenu() {
  const m = useMessages(shellMessages);
  const { viewer } = useViewerScope();
  const logout = useLogout();
  const navigate = useNavigate();
  const { preference } = useColorScheme();
  const locale = useLocale();
  const name = m.userName(viewer.username, logout.isPending ? m.signingOut : roleLabel(viewer.role));
  const tip = useTooltip(name);
  const menu = useMenu({
    label: m.account,
    actions: [
      { id: "account", label: m.account, icon: <UserRound size={16} />, group: viewer.username, onSelect: () => void navigate({ to: "/settings/account" }) },
      { id: "settings", label: m.settings, icon: <Settings size={16} />, group: viewer.username, onSelect: () => void navigate({ to: "/settings" }) },
      {
        kind: "choice",
        id: "appearance",
        label: m.appearance,
        group: APPEARANCE_GROUP,
        untitledGroup: true,
        options: colorSchemeOptions.map((option) => ({ value: option.value, label: option.label, icon: <option.icon size={16} aria-hidden="true" /> })),
        value: preference,
        onChange: (value) => setColorSchemePreference(value as ColorSchemePreference),
      },
      ...(LOCALE_SWITCH_ENABLED
        ? [
            {
              kind: "choice" as const,
              id: "language",
              label: m.language,
              group: APPEARANCE_GROUP,
              untitledGroup: true,
              options: localeOptions.map((option) => ({ value: option.value, label: option.label, icon: option.icon() })),
              value: locale.preference,
              onChange: (value: string) => setLocalePreference(value as LocalePreference),
            },
          ]
        : []),
      { id: "logout", label: m.signOut, icon: <LogOut size={16} />, group: LOGOUT_GROUP, untitledGroup: true, onSelect: () => logout.mutate(), disabled: logout.isPending },
    ],
  });
  return (
    <>
      <button
        type="button"
        className={styles.trigger}
        aria-label={name}
        aria-busy={logout.isPending || undefined}
        {...menu.triggerProps}
        onPointerEnter={tip.triggerProps.onPointerEnter}
        onPointerLeave={tip.triggerProps.onPointerLeave}
        onPointerDown={tip.triggerProps.onPointerDown}
      >
        <Avatar name={viewer.username} />
      </button>
      {tip.tooltip}
      {menu.menu}
      {logout.isError ? (
        <div className={styles.error}>
          <FailureNotice error={logout.error} context="write" title={m.signOutFailed} action={<Button onClick={() => logout.mutate()}>{m.retry}</Button>} />
        </div>
      ) : null}
    </>
  );
}
