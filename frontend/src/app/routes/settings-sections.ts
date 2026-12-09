import { AudioLines, BarChart3, CalendarHeart, DatabaseBackup, Globe, History, Info, LibraryBig, MonitorSmartphone, Puzzle, Speaker, UserRound, Users, type LucideIcon } from "lucide-react";
import { StewardIcon } from "../shell/nav-items";
import type { UserRole } from "../../features/auth";
import { messagesFor } from "../../shared/i18n";
import { routeMessages } from "./messages";

export type SettingsSection = {
  to: "/settings/account" | "/settings/playback" | "/settings/agent" | "/settings/library" | "/settings/recommendations" | "/settings/plugins" | "/settings/members" | "/settings/operations" | "/settings/backups" | "/settings/devices" | "/settings/network" | "/settings/clients" | "/settings/insights" | "/settings/about";
  label: string;
  icon: LucideIcon;
  /** 只有管理员看到；页面仍由路由里的 AdminGate 把关，后端也独立鉴权，这里只决定显示。 */
  adminOnly: boolean;
  /** 分栏里的小标题；没有的栏目排在最前、不带小标题。 */
  group?: string;
  /** 内容区更宽（曲库里有目录列表与记录表格）。 */
  wide?: boolean;
};

/** 名字按当前语言取（getter）。 */
const t = () => messagesFor(routeMessages);

export const settingsSections: readonly SettingsSection[] = [
  { to: "/settings/account", get label() { return t().account; }, icon: UserRound, adminOnly: false },
  { to: "/settings/playback", get label() { return t().playback; }, icon: AudioLines, adminOnly: false },
  { to: "/settings/agent", label: "Agent", icon: StewardIcon, adminOnly: false },
  { to: "/settings/about", get label() { return t().about; }, icon: Info, adminOnly: false },
  { to: "/settings/library", get label() { return t().library; }, icon: LibraryBig, adminOnly: true, get group() { return t().manage; }, wide: true },
  { to: "/settings/recommendations", get label() { return t().recommendations; }, icon: CalendarHeart, adminOnly: true, get group() { return t().manage; } },
  { to: "/settings/plugins", get label() { return t().plugins; }, icon: Puzzle, adminOnly: true, get group() { return t().manage; } },
  { to: "/settings/members", get label() { return t().members; }, icon: Users, adminOnly: true, get group() { return t().manage; } },
  { to: "/settings/devices", get label() { return t().lanDevices; }, icon: Speaker, adminOnly: true, get group() { return t().manage; } },
  { to: "/settings/network", get label() { return t().network; }, icon: Globe, adminOnly: true, get group() { return t().manage; } },
  { to: "/settings/clients", get label() { return t().clients; }, icon: MonitorSmartphone, adminOnly: true, get group() { return t().manage; } },
  { to: "/settings/operations", get label() { return t().operations; }, icon: History, adminOnly: true, get group() { return t().manage; }, wide: true },
  { to: "/settings/backups", get label() { return t().backups; }, icon: DatabaseBackup, adminOnly: true, get group() { return t().manage; } },
  { to: "/settings/insights", get label() { return t().insights; }, icon: BarChart3, adminOnly: true, get group() { return t().manage; } },
];

/** 当前角色在设置分栏里看到的栏目：成员只有“账号”“播放”“Agent”与“关于”。 */
export function visibleSettingsSections(role: UserRole): SettingsSection[] {
  return settingsSections.filter((section) => !section.adminOnly || role === "admin");
}

/** 地址所在的栏目：扫描详情（/settings/library/scans/…）算在“曲库”下。 */
export function settingsSectionAt(pathname: string): SettingsSection | undefined {
  return settingsSections.find((section) => pathname === section.to || pathname.startsWith(`${section.to}/`));
}

/** 按小标题把栏目分段，保持原来的顺序；相邻且小标题相同的栏目在同一段。 */
export function groupSettingsSections(sections: readonly SettingsSection[]): { group: SettingsSection["group"]; sections: SettingsSection[] }[] {
  const groups: { group: SettingsSection["group"]; sections: SettingsSection[] }[] = [];
  for (const section of sections) {
    const last = groups.at(-1);
    if (last !== undefined && last.group === section.group) last.sections.push(section);
    else groups.push({ group: section.group, sections: [section] });
  }
  return groups;
}
