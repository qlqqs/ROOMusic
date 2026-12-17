import { Award, Disc3, Heart, History, Inbox, LayoutDashboard, ListMusic, MicVocal, Music, Sparkles, Star, type LucideIcon } from "lucide-react";
import type { UserRole } from "../../features/auth";
import { messagesFor } from "../../shared/i18n";
import { shellMessages } from "./messages";

/** 管家的图标（星光，常见的 AI 标识）：侧栏、宽屏顶栏、窄屏标签栏与设置里的管家页共用。机器人只表示“模型写的值”，不用于管家。 */
export const StewardIcon: LucideIcon = Sparkles;

export type NavItem = {
  to: "/" | "/steward" | "/albums" | "/songs" | "/artists" | "/me/liked" | "/me/favorites" | "/me/ratings" | "/me/history" | "/me/playlists" | "/inbox";
  label: string;
  icon: LucideIcon;
  /** 只有管理员看到；后端仍然独立鉴权，这里只决定显示。 */
  adminOnly: boolean;
  /** 分组小标题；null 表示不分组。 */
  group: string | null;
  /** 艺人功能（M5 ⑤）的入口：只在后端有艺人能力（整理中或已就绪）时出现。 */
  artists?: true;
  /** “我的歌单”：旁边有展开收起按钮，展开后列出歌单。 */
  playlists?: true;
  /** 待办入口：本会话已经读到数量时在右侧显示（取自缓存，不为此发请求）。管家的数量是有新回答还没看的对话。 */
  todo?: "inbox" | "steward";
  /** 管家入口：管家可用时才出现，名字取自管家设置（label 只是默认名）。 */
  steward?: true;
};

// 只列真实可用的页面。扫描目录、成员、操作记录与备份在设置页里（入口在侧栏底部，固定在导航下方）。
// 管理员的待办工具叫“管理”而不是“资料库”：常见音乐应用里“资料库”指自己的音乐，容易误会。
/** 名字按当前语言取（getter），换语言重载后跟着换。 */
const t = () => messagesFor(shellMessages);

const navItems: readonly NavItem[] = [
  { to: "/", get label() { return t().overview; }, icon: LayoutDashboard, adminOnly: false, get group() { return t().groupListen; } },
  { to: "/steward", get label() { return t().steward; }, icon: StewardIcon, adminOnly: false, get group() { return t().groupListen; }, steward: true, todo: "steward" },
  { to: "/albums", get label() { return t().albums; }, icon: Disc3, adminOnly: false, get group() { return t().groupListen; } },
  { to: "/songs", get label() { return t().songs; }, icon: Music, adminOnly: false, get group() { return t().groupListen; } },
  { to: "/artists", get label() { return t().artists; }, icon: MicVocal, adminOnly: false, get group() { return t().groupListen; }, artists: true },
  { to: "/me/liked", get label() { return t().liked; }, icon: Heart, adminOnly: false, get group() { return t().groupMyMusic; } },
  { to: "/me/favorites", get label() { return t().favorites; }, icon: Star, adminOnly: false, get group() { return t().groupMyMusic; } },
  { to: "/me/ratings", get label() { return t().ratings; }, icon: Award, adminOnly: false, get group() { return t().groupMyMusic; } },
  { to: "/me/history", get label() { return t().history; }, icon: History, adminOnly: false, get group() { return t().groupMyMusic; } },
  { to: "/me/playlists", get label() { return t().playlists; }, icon: ListMusic, adminOnly: false, get group() { return t().groupMyMusic; }, playlists: true },
  { to: "/inbox", get label() { return t().inbox; }, icon: Inbox, adminOnly: true, get group() { return t().groupManage; }, todo: "inbox" },
];

/** 侧栏里这个地址的名字；不是侧栏入口时是 undefined（管家的页面上下文用它给列表页起名）。 */
export function navLabelOf(path: string): string | undefined {
  return navItems.find((item) => item.to === path)?.label;
}

export type NavGroup = { label: string | null; items: readonly NavItem[] };

/**
 * 当前角色可见的导航，按分组小标题归并（保持首次出现的顺序）。artists 为 false 时不列艺人功能的入口
 * （后端的 artists_state 是 unavailable，或目录状态还没读到）；steward 为 false 时不列管家（管理员关闭了成员使用，或设置还没读到）。
 * 侧栏的管家打开整页对话；宽屏顶栏的管家按钮仍开合浮起的卡片。
 */
export function visibleNavGroups(role: UserRole, { artists = true, steward = true }: { artists?: boolean; steward?: boolean } = {}): NavGroup[] {
  const groups: NavGroup[] = [];
  for (const item of navItems) {
    if (item.adminOnly && role !== "admin") continue;
    if (item.artists === true && !artists) continue;
    if (item.steward === true && !steward) continue;
    const existing = groups.find((group) => group.label === item.group);
    if (existing === undefined) groups.push({ label: item.group, items: [item] });
    else groups.splice(groups.indexOf(existing), 1, { label: existing.label, items: [...existing.items, item] });
  }
  return groups;
}
