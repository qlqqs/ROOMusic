import { createContext, useContext, type ReactNode } from "react";
import type { ReferenceArtworkDTO } from "../api/decoders";
import type { StewardPageContext, StewardPlaybackContext } from "./context";
import type { StewardDraftPlaylist } from "../draft/drafts";

// 管家从外面拿到的东西：当前页面、正在播放，以及个人数据变了之后怎么刷新。steward 不导入其他 feature，
// 这些由 app 组合（路由、查询缓存、播放器与各 feature 的查询键），经这里传进来。

/** 管家的工具改了哪类数据：收藏、歌单、播放历史；C6 起还有曲库（专辑的修正、归组、默认版本、核对、认领与撤销）与艺人（合并、拆开、改名、忽略候选）。 */
export type StewardDataScope = "favorites" | "playlists" | "history" | "catalog" | "artists";

/** 回答里引用的对象的封面（对话卡片）：艺人是头像，其余是封面；app 没有封面可画时返回 null，管家显示占位。 */
export type StewardReferenceArt = {
  kind: "album" | "release" | "track" | "artist" | "playlist" | "external";
  id: string;
  name: string;
  artwork: ReferenceArtworkDTO | null;
};

/** 卡片上的播放：专辑放代表版本，版本放整张，曲目只放这一首，歌单放全部。 */
export type StewardReferencePlay =
  | { kind: "release"; releaseId: string; groupId: string; title: string }
  | { kind: "track"; trackId: string; title: string }
  | { kind: "playlist"; playlistId: string; title: string };

export type StewardHost = {
  /** 正在看的页面；整页对话里是 null。 */
  page: StewardPageContext | null;
  /** 正在控制的分区与正在放的曲目；还没读到分区时是 null。 */
  playback: StewardPlaybackContext | null;
  /** 让这类数据的查询失效。 */
  refreshData: (scope: StewardDataScope) => void;
  /** 对话卡片的封面、播放键与播放控制卡（播放区 ID 为 null 时是正在控制的播放区）：由 app 组合，没有时显示占位、不显示播放。 */
  renderArt?: (art: StewardReferenceArt) => ReactNode;
  renderPlay?: (play: StewardReferencePlay) => ReactNode;
  renderPlaybackCard?: (zoneId: string | null) => ReactNode;
  /** 歌单草稿卡（播放、加入队列、保存为歌单）：由 app 组合；没有时不显示草稿。 */
  renderDraftPlaylist?: (draft: StewardDraftPlaylist) => ReactNode;
};

const noHost: StewardHost = { page: null, playback: null, refreshData: () => {} };

const HostContext = createContext<StewardHost>(noHost);

export function StewardHostProvider({ value, children }: { value: StewardHost; children: ReactNode }) {
  return <HostContext value={value}>{children}</HostContext>;
}

export function useStewardHost(): StewardHost {
  return useContext(HostContext);
}

export function usePageContext(): StewardPageContext | null {
  return useStewardHost().page;
}

export function usePlaybackContext(): StewardPlaybackContext | null {
  return useStewardHost().playback;
}
