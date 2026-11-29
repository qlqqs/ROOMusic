import { ArrowRightLeft, Award, ClipboardCheck, Combine, Disc3, Globe2, Heart, History, LayoutDashboard, ListMusic, MicVocal, Sparkles, Star, type LucideIcon } from "lucide-react";
import type { UserRole } from "../../features/auth";

/** 管家的图标（星光，常见的 AI 标识）：侧栏、宽屏顶栏、窄屏标签栏与设置里的管家页共用。机器人只表示“模型写的值”，不用于管家。 */
export const StewardIcon: LucideIcon = Sparkles;

export type NavItem = {
  to: "/" | "/steward" | "/albums" | "/artists" | "/me/liked" | "/me/favorites" | "/me/ratings" | "/me/history" | "/me/playlists" | "/issues" | "/matches" | "/claims" | "/artist-candidates";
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
  todo?: "issues" | "conflicts" | "claims" | "artistCandidates" | "steward";
  /** 管家入口：管家可用时才出现，名字取自管家设置（label 只是默认名）。 */
  steward?: true;
};

// 只列真实可用的页面。扫描目录、成员、操作记录与备份在设置页里（入口在侧栏底部，固定在导航下方）。
// 管理员的待办工具叫“管理”而不是“资料库”：常见音乐应用里“资料库”指自己的音乐，容易误会。
const navItems: readonly NavItem[] = [
  { to: "/", label: "概览", icon: LayoutDashboard, adminOnly: false, group: "聆听" },
  { to: "/steward", label: "管家", icon: StewardIcon, adminOnly: false, group: "聆听", steward: true, todo: "steward" },
  { to: "/albums", label: "专辑", icon: Disc3, adminOnly: false, group: "聆听" },
  { to: "/artists", label: "艺人", icon: MicVocal, adminOnly: false, group: "聆听", artists: true },
  { to: "/me/liked", label: "我喜欢的音乐", icon: Heart, adminOnly: false, group: "我的音乐" },
  { to: "/me/favorites", label: "我的收藏", icon: Star, adminOnly: false, group: "我的音乐" },
  { to: "/me/ratings", label: "我的评分", icon: Award, adminOnly: false, group: "我的音乐" },
  { to: "/me/history", label: "播放历史", icon: History, adminOnly: false, group: "我的音乐" },
  { to: "/me/playlists", label: "我的歌单", icon: ListMusic, adminOnly: false, group: "我的音乐", playlists: true },
  { to: "/issues", label: "元数据", icon: ClipboardCheck, adminOnly: true, group: "管理", todo: "issues" },
  { to: "/matches", label: "外部匹配", icon: Globe2, adminOnly: true, group: "管理", todo: "conflicts" },
  { to: "/claims", label: "待认领", icon: ArrowRightLeft, adminOnly: true, group: "管理", todo: "claims" },
  { to: "/artist-candidates", label: "重复艺人", icon: Combine, adminOnly: true, group: "管理", artists: true, todo: "artistCandidates" },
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
