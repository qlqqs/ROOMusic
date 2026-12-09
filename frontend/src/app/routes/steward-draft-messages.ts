import { defineMessages } from "../../shared/i18n";
import { formatCount } from "../../shared/lib/number";

const n = formatCount;
const tracksEn = (count: number) => (count === 1 ? "1 track" : `${n(count)} tracks`);

/** 管家歌单草稿卡的文字。 */
export const stewardDraftMessages = defineMessages({
  zh: {
    draft: (title: string) => `歌单草稿《${title}》`,
    version: (version: number) => `第 ${n(version)} 版`,
    meta: (count: number, duration: string) => `${n(count)} 首，${duration}`,
    change: (from: number, added: number, removed: number) => `相比第 ${n(from)} 版加了 ${n(added)} 首、去了 ${n(removed)} 首`,
    changeHead: (from: number) => `相比第 ${n(from)} 版`,
    allTracks: "全部曲目",
    showRest: (count: number) => `显示其余 ${n(count)} 首`,
    showLess: "收起",
    superseded: (title: string, version: number, by: number) => `${title}：第 ${n(version)} 版，已更新为第 ${n(by)} 版`,
    play: (title: string) => `播放《${title}》`,
    enqueue: (title: string) => `把《${title}》加入队列`,
    save: "保存为歌单",
    saveTitle: "保存为歌单",
    savedAs: "已保存为",
    loadFailed: "无法加载草稿里的曲目",
    retry: "重试",
    missing: (count: number) => `${n(count)} 首已不在曲库里`,
    nothingPlayable: "草稿里没有能在这里播放的曲目",
    playing: (count: number) => `正在播放草稿里的 ${n(count)} 首`,
    playingPart: (count: number, skipped: number) => `正在播放草稿里的 ${n(count)} 首，跳过了 ${n(skipped)} 首不能播放的`,
    enqueued: (count: number) => `已把 ${n(count)} 首加入队列`,
    enqueuedPart: (count: number, skipped: number) => `已把 ${n(count)} 首加入队列，跳过了 ${n(skipped)} 首不能播放的`,
  },
  en: {
    draft: (title) => `Playlist draft “${title}”`,
    version: (version) => `Version ${n(version)}`,
    meta: (count, duration) => `${tracksEn(count)}, ${duration}`,
    change: (from, added, removed) => `${n(added)} added and ${n(removed)} removed since version ${n(from)}`,
    changeHead: (from) => `Since version ${n(from)}`,
    allTracks: "All tracks",
    showRest: (count) => `Show ${tracksEn(count)} more`,
    showLess: "Show less",
    superseded: (title, version, by) => `${title}: version ${n(version)}, updated to version ${n(by)}`,
    play: (title) => `Play “${title}”`,
    enqueue: (title) => `Add “${title}” to queue`,
    save: "Save as playlist",
    saveTitle: "Save as playlist",
    savedAs: "Saved as",
    loadFailed: "Couldn’t load the tracks in this draft",
    retry: "Retry",
    missing: (count) => `${tracksEn(count)} no longer in the library`,
    nothingPlayable: "Nothing in this draft can play here",
    playing: (count) => `Playing ${tracksEn(count)} from the draft`,
    playingPart: (count, skipped) => `Playing ${tracksEn(count)} from the draft. Skipped ${n(skipped)} that can’t play here`,
    enqueued: (count) => `Added ${tracksEn(count)} to the queue`,
    enqueuedPart: (count, skipped) => `Added ${tracksEn(count)} to the queue. Skipped ${n(skipped)} that can’t play here`,
  },
});
